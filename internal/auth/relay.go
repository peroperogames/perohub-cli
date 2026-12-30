package auth

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/output"
)

const (
	RelayStatePrefix  = "r1."
	RelayKeyDomainSep = "perohub-cli-relay-v1:"
)

// RelayCipherPayload 对应浏览器 /cli-auth/callback 加密提交至 /api/auth/cli-relay 的密文载荷。
type RelayCipherPayload struct {
	EphPublicKey string `json:"ephPublicKey"`
	IV           string `json:"iv"`
	Ciphertext   string `json:"ciphertext"`
}

// GenerateRelayKeyPair 生成临时 P-256 ECDH 密钥对（私钥 32 字节，公钥 65 字节未压缩点），与浏览器 Web Crypto 兼容。
func GenerateRelayKeyPair() (privRaw []byte, pubRaw []byte, err error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("生成临时 P-256 密钥失败: %w", err)
	}
	return priv.Bytes(), priv.PublicKey().Bytes(), nil
}

// DeriveRelayAESKey 按双方约定计算 32 字节 AES-256 密钥：SHA-256(sharedSecret || "perohub-cli-relay-v1:" || relayID)。
func DeriveRelayAESKey(sharedSecret []byte, relayID string) []byte {
	h := sha256.New()
	_, _ = h.Write(sharedSecret)
	_, _ = h.Write([]byte(RelayKeyDomainSep + relayID))
	return h.Sum(nil)
}

// DecryptRelayPayload 使用 CLI 临时 P-256 私钥解密浏览器提交的 AES-256-GCM 密文，恢复 {code, state}。
func DecryptRelayPayload(privRaw []byte, relayID, ephPubB64, ivB64, ciphertextB64 string) (code, state string, err error) {
	priv, err := ecdh.P256().NewPrivateKey(privRaw)
	if err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"本地中转私钥损坏，无法解密回执", "请重新运行 perohub-cli auth login")
	}
	ephPubRaw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(ephPubB64))
	if err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"中转临时公钥格式无效", "")
	}
	ephPub, err := ecdh.P256().NewPublicKey(ephPubRaw)
	if err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"中转临时公钥不合法", "")
	}
	iv, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(ivB64))
	if err != nil || len(iv) != 12 {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"中转密文 IV 长度无效", "")
	}
	ct, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(ciphertextB64))
	if err != nil || len(ct) < 16 {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"中转密文格式无效", "")
	}

	shared, err := priv.ECDH(ephPub)
	if err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"ECDH 密钥协商失败", "")
	}
	aesKey := DeriveRelayAESKey(shared, relayID)
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	plain, err := gcm.Open(nil, iv, ct, []byte(relayID))
	if err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"中转密文认证解密失败（可能已被篡改或密钥不匹配）", "请重新运行 perohub-cli auth login")
	}

	var obj struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(plain, &obj); err != nil {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"解密后的回执 JSON 格式无效", "")
	}
	code = strings.TrimSpace(obj.Code)
	state = strings.TrimSpace(obj.State)
	if code == "" || state == "" {
		return "", "", output.NewError(output.ExitAuth, "authentication", "relay_decrypt_failed",
			"解密后的回执缺少 code 或 state", "")
	}
	return code, state, nil
}

func sha256HexString(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func relayBaseOrigin(callbackURL, hostOrigin string) string {
	if h := strings.TrimRight(strings.TrimSpace(hostOrigin), "/"); h != "" {
		return h
	}
	if u, err := url.Parse(strings.TrimSpace(callbackURL)); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return ""
}

type relayHTTPError struct {
	status int
}

func (e *relayHTTPError) Error() string {
	return fmt.Sprintf("relay create HTTP %d", e.status)
}

func (e *relayHTTPError) retryable() bool {
	return e.status >= 500 || e.status == http.StatusTooManyRequests
}

// CreateRelaySlot 在 Perohub 宿主创建短时端到端加密中转槽（仅上传临时公钥与 SHA-256 摘要，不经手任何 Token）。
func (m *Manager) CreateRelaySlot(ctx context.Context, origin string, pubRaw []byte, nonce, pollSecret string) (string, int, error) {
	endpoint := strings.TrimRight(origin, "/") + "/api/auth/cli-relay"
	body, err := json.Marshal(map[string]string{
		"publicKey":      base64.RawURLEncoding.EncodeToString(pubRaw),
		"nonceHash":      sha256HexString(nonce),
		"pollSecretHash": sha256HexString(pollSecret),
	})
	if err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := m.safeHTTPClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", 0, &relayHTTPError{status: resp.StatusCode}
	}
	var out struct {
		RelayID   string `json:"relayId"`
		ExpiresIn int    `json:"expiresIn"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.RelayID) == "" {
		return "", 0, fmt.Errorf("relay create invalid response")
	}
	return strings.TrimSpace(out.RelayID), out.ExpiresIn, nil
}

// PollRelaySlot 轮询中转槽状态；就绪时服务端会立即原子销毁槽位并返回密文。
func (m *Manager) PollRelaySlot(ctx context.Context, origin, relayID, pollSecret string) (*RelayCipherPayload, bool, error) {
	endpoint := strings.TrimRight(origin, "/") + "/api/auth/cli-relay/" + url.PathEscape(relayID) + "/poll"
	body, err := json.Marshal(map[string]string{"pollSecret": pollSecret})
	if err != nil {
		return nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := m.safeHTTPClient().Do(req)
	if err != nil {
		return nil, false, output.NewError(output.ExitError, "network", "relay_poll_failed",
			fmt.Sprintf("轮询登录中转槽失败: %v", err), "")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, output.NewError(output.ExitAuth, "authentication", "relay_expired",
			"自动登录中转槽已过期或已被消费", "请重新运行 perohub-cli auth login")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, output.NewError(output.ExitError, "upstream", "relay_poll_http_error",
			fmt.Sprintf("登录中转槽返回异常状态 HTTP %d", resp.StatusCode), "")
	}
	var res struct {
		Status       string `json:"status"`
		EphPublicKey string `json:"ephPublicKey"`
		IV           string `json:"iv"`
		Ciphertext   string `json:"ciphertext"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, false, output.NewError(output.ExitError, "upstream", "relay_invalid_response",
			"解析登录中转响应失败", "")
	}
	switch res.Status {
	case "pending":
		return nil, true, nil
	case "ready":
		return &RelayCipherPayload{
			EphPublicKey: res.EphPublicKey,
			IV:           res.IV,
			Ciphertext:   res.Ciphertext,
		}, false, nil
	default:
		return nil, false, output.NewError(output.ExitAuth, "authentication", "relay_expired",
			"自动登录中转状态无效或已过期", "请重新运行 perohub-cli auth login")
	}
}
