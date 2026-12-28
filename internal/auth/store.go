package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// IdentitySource 唯一标识一个 Perohub 宿主 + pero-user + 飞书应用身份源。
// 凭据必须与 IdentitySource 强绑定，身份源变化时旧凭据绝不跨环境复用。
type IdentitySource struct {
	HostOrigin  string `json:"hostOrigin"`
	PeroUserURL string `json:"peroUserUrl"`
	FeishuAppID string `json:"feishuAppId"`
}

// SourceFromProfile 从 Profile 构造规范化的身份源指纹。
func SourceFromProfile(p config.Profile) IdentitySource {
	return IdentitySource{
		HostOrigin:  strings.TrimRight(strings.ToLower(strings.TrimSpace(p.HostWebOrigin)), "/"),
		PeroUserURL: strings.TrimRight(strings.ToLower(strings.TrimSpace(p.PeroUserURL)), "/"),
		FeishuAppID: strings.TrimSpace(p.FeishuAppID),
	}
}

// SourceID 返回用于命名空间隔离的稳定摘要。
func (s IdentitySource) SourceID() string {
	raw := fmt.Sprintf("%s|%s|%s", s.HostOrigin, s.PeroUserURL, s.FeishuAppID)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

// StoredCredential 是落盘（或写入 OS 密钥链）的独立 CLI 会话凭据。
type StoredCredential struct {
	SchemaVersion int            `json:"schemaVersion"`
	Account       string         `json:"account"`
	UserID        string         `json:"userId"`
	DisplayName   string         `json:"displayName,omitempty"`
	Source        IdentitySource `json:"source"`
	Token         string         `json:"token"`
	SID           string         `json:"sid,omitempty"`
	JTI           string         `json:"jti,omitempty"`
	Generation    int64          `json:"generation"`
	LoginAt       int64          `json:"loginAt,omitempty"`
	IssuedAt      int64          `json:"issuedAt"`
	ExpiresAt     int64          `json:"expiresAt"`
	Invalidated   bool           `json:"invalidated,omitempty"`
	InvalidReason string         `json:"invalidReason,omitempty"`
	UpdatedAt     string         `json:"updatedAt"`
}

// JWTClaims 提取 pero-user JWT 中的非机密元数据字段（不验签，仅作本地生命周期与 jti 跟踪）。
type JWTClaims struct {
	UserID   string
	NickName string
	SID      string
	JTI      string
	LoginAt  int64
	IssuedAt int64
	Exp      int64
}

// ParseJWTClaimsUnsafe 解析 JWT payload 中的标准声明（签名校验由 pero-user 服务端执行）。
func ParseJWTClaimsUnsafe(token string) (*JWTClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, errors.New("令牌不是合法 JWT 格式")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("解析 JWT payload 失败: %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, fmt.Errorf("反序列化 JWT claims 失败: %w", err)
	}
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				switch tv := v.(type) {
				case string:
					if strings.TrimSpace(tv) != "" {
						return strings.TrimSpace(tv)
					}
				case float64:
					return fmt.Sprintf("%.0f", tv)
				}
			}
		}
		return ""
	}
	getInt := func(keys ...string) int64 {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				switch tv := v.(type) {
				case float64:
					return int64(tv)
				case json.Number:
					if n, e := tv.Int64(); e == nil {
						return n
					}
				}
			}
		}
		return 0
	}
	claims := &JWTClaims{
		UserID:   getStr("ID", "user_id", "sub", "id"),
		NickName: getStr("NickName", "nick_name", "name"),
		SID:      getStr("sid"),
		JTI:      getStr("jti"),
		LoginAt:  getInt("login_at"),
		IssuedAt: getInt("iat"),
		Exp:      getInt("exp"),
	}
	if claims.LoginAt == 0 {
		claims.LoginAt = claims.IssuedAt
	}
	return claims, nil
}

// StoreBackend 抽象凭据读写介质（默认原子文件 0600，支持注入故障测试与 OS 密钥链适配）。
type StoreBackend interface {
	Read(key string) ([]byte, error)
	Write(key string, data []byte) error
	Delete(key string) error
	ListKeys(prefix string) ([]string, error)
}

// FileStoreBackend 使用 0600 原子文件实现无头环境与跨平台可靠的凭据持久化。
type FileStoreBackend struct {
	Dir string
}

func (f *FileStoreBackend) pathFor(key string) (string, error) {
	if strings.Contains(key, "..") || strings.ContainsAny(key, `/\`) {
		return "", fmt.Errorf("非法的凭据存储键: %q", key)
	}
	return filepath.Join(f.Dir, key+".json"), nil
}

func (f *FileStoreBackend) Read(key string) ([]byte, error) {
	p, err := f.pathFor(key)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

func (f *FileStoreBackend) Write(key string, data []byte) error {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	p, err := f.pathFor(key)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.Dir, ".cred-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (f *FileStoreBackend) Delete(key string) error {
	p, err := f.pathFor(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (f *FileStoreBackend) ListKeys(prefix string) ([]string, error) {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		k := strings.TrimSuffix(e.Name(), ".json")
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// CredentialStore 封装多账号命名空间隔离与身份源绑定校验。
type CredentialStore struct {
	Dir     string
	Backend StoreBackend
}

// NewCredentialStore 创建凭据存储实例（支持 macOS/Windows 密钥链封装回退至 0600 原子文件）。
func NewCredentialStore(dir string) *CredentialStore {
	return &CredentialStore{
		Dir:     dir,
		Backend: defaultBackend(dir),
	}
}

func credKey(source IdentitySource, account string) string {
	acctHash := sha256.Sum256([]byte(strings.TrimSpace(account)))
	return fmt.Sprintf("cred_%s_%s", source.SourceID(), hex.EncodeToString(acctHash[:8]))
}

func (s *CredentialStore) LockPath(source IdentitySource, account string) string {
	return filepath.Join(s.Dir, "locks", credKey(source, account)+".lock")
}

// Save 保存凭据并强制绑定身份源与时间戳。
func (s *CredentialStore) Save(cred *StoredCredential) error {
	if cred == nil {
		return errors.New("凭据为空")
	}
	if cred.Account == "" {
		cred.Account = cred.UserID
	}
	if cred.Account == "" {
		return errors.New("凭据缺少 account / userId")
	}
	cred.SchemaVersion = 1
	cred.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(cred, "", "  ")
	if err != nil {
		return err
	}
	return s.Backend.Write(credKey(cred.Source, cred.Account), data)
}

// Delete 删除指定身份源和账号的凭据。
func (s *CredentialStore) Delete(source IdentitySource, account string) error {
	return s.Backend.Delete(credKey(source, account))
}

// ListForSource 列出绑定到指定 IdentitySource 的全部本地已登录账号。
func (s *CredentialStore) ListForSource(source IdentitySource) ([]*StoredCredential, error) {
	prefix := fmt.Sprintf("cred_%s_", source.SourceID())
	keys, err := s.Backend.ListKeys(prefix)
	if err != nil {
		return nil, err
	}
	var out []*StoredCredential
	for _, k := range keys {
		raw, rErr := s.Backend.Read(k)
		if rErr != nil {
			continue
		}
		var c StoredCredential
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		// 严格二次验证身份源字段完全匹配
		if c.Source != source {
			continue
		}
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out, nil
}

// Resolve 按身份源和可选账号名查找凭据；共享宿主机存在多账号且未显式指定时 fail-closed 拒绝。
func (s *CredentialStore) Resolve(source IdentitySource, explicitAccount string) (*StoredCredential, error) {
	explicitAccount = strings.TrimSpace(explicitAccount)
	if explicitAccount != "" {
		raw, err := s.Backend.Read(credKey(source, explicitAccount))
		if err != nil {
			// 允许按 userId 匹配账号列表
			all, lErr := s.ListForSource(source)
			if lErr == nil {
				for _, c := range all {
					if c.Account == explicitAccount || c.UserID == explicitAccount {
						return c, nil
					}
				}
			}
			return nil, output.NewError(output.ExitAuth, "authentication", "not_logged_in",
				fmt.Sprintf("未找到账号 %q 在当前环境（%s）的登录凭据", explicitAccount, source.HostOrigin),
				"请先运行 perohub-cli auth login 完成独立 CLI 会话登录")
		}
		var c StoredCredential
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, output.NewError(output.ExitAuth, "authentication", "corrupt_credential",
				"本地凭据文件损坏，已拒绝读取", "请重新运行 perohub-cli auth login")
		}
		if c.Source != source {
			return nil, output.NewError(output.ExitAuth, "authentication", "identity_source_mismatch",
				"凭据绑定的身份源与当前 Profile 不匹配，已拒绝跨环境复用",
				"请运行 perohub-cli auth login 为当前环境建立独立会话")
		}
		return &c, nil
	}

	all, err := s.ListForSource(source)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, output.NewError(output.ExitAuth, "authentication", "not_logged_in",
			fmt.Sprintf("当前环境（%s）尚未登录", source.HostOrigin),
			"请运行 perohub-cli auth login（终端交互）或 perohub-cli auth login --no-wait（Agent / 远程 OpenChamber 两步授权）")
	}
	if len(all) > 1 {
		var choices []string
		for _, c := range all {
			label := c.Account
			if c.DisplayName != "" {
				label = fmt.Sprintf("%s(%s)", c.Account, c.DisplayName)
			}
			choices = append(choices, label)
		}
		return nil, output.NewError(output.ExitAuth, "authentication", "ambiguous_account",
			fmt.Sprintf("当前凭据空间存在 %d 个已登录账号（%s），共享宿主机模式下禁止隐式猜测", len(all), strings.Join(choices, ", ")),
			"请显式指定 --account <id>、环境变量 PEROHUB_ACCOUNT，或执行 perohub-cli context use --set-account <id>；也可通过 --credential-dir / PEROHUB_CREDENTIAL_DIR 隔离个人凭据空间")
	}
	return all[0], nil
}
