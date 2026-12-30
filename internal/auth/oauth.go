package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

const (
	PendingStateTTL = 5 * time.Minute
	ReceiptPrefix   = "phcode_"
)

// PendingRemoteState 保存在本地凭据命名空间中，用于静态回执页或自动加密中转登录校验 state。
type PendingRemoteState struct {
	State             string         `json:"state"`
	AccountAlias      string         `json:"accountAlias,omitempty"`
	Source            IdentitySource `json:"source"`
	RemoteCallbackURL string         `json:"remoteCallbackUrl"`
	RelayID           string         `json:"relayId,omitempty"`
	RelayOrigin       string         `json:"relayOrigin,omitempty"`
	RelayPollSecret   string         `json:"relayPollSecret,omitempty"`
	RelayPrivKey      string         `json:"relayPrivKey,omitempty"`
	CreatedAt         int64          `json:"createdAt"`
	ExpiresAt         int64          `json:"expiresAt"`
}

// RemoteStartResult 返回给用户/Agent 的授权启动指引。
type RemoteStartResult struct {
	AuthURL             string `json:"authUrl"`
	RemoteCallbackURL   string `json:"remoteCallbackUrl"`
	RelayEnabled        bool   `json:"relayEnabled"`
	RelayFallbackReason string `json:"relayFallbackReason,omitempty"`
	StateHint           string `json:"stateHint"`
	ExpiresAt           string `json:"expiresAt"`
	QRText              string `json:"qrText,omitempty"`
	Instructions        string `json:"instructions"`
}

// HandoffEnvelope 用于跨机安全导出/导入一个**全新独立**的 CLI 会话（绝不复用浏览器或本机已有会话）。
type HandoffEnvelope struct {
	SchemaVersion int            `json:"schemaVersion"`
	Kind          string         `json:"kind"`
	Source        IdentitySource `json:"source"`
	Token         string         `json:"token"`
	UserID        string         `json:"userId"`
	DisplayName   string         `json:"displayName,omitempty"`
	SID           string         `json:"sid,omitempty"`
	ExportedAt    string         `json:"exportedAt"`
}

// BuildFeishuAuthURL 构造标准飞书 OAuth 授权地址。
func BuildFeishuAuthURL(profile config.Profile, redirectURI, state string) (string, error) {
	if strings.TrimSpace(profile.FeishuAuthorizationURL) == "" || strings.TrimSpace(profile.FeishuAppID) == "" {
		return "", output.NewError(output.ExitError, "configuration", "feishu_config_missing",
			"Profile 缺少 feishuAuthorizationUrl 或 feishuAppId 配置", "")
	}
	u, err := url.Parse(profile.FeishuAuthorizationURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", profile.FeishuAppID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ValidateRemoteCallbackURL 拒绝误指现有 Web 自动消费回调（/auth/callback 与 /api/auth/feishu/callback）。
func ValidateRemoteCallbackURL(raw string, allowInsecureHTTP bool) (string, error) {
	if err := config.ValidateServiceURL(raw, allowInsecureHTTP); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "/auth/callback" || p == "/api/auth/feishu/callback" {
		return "", output.NewError(output.ExitValidation, "validation", "forbidden_web_callback",
			fmt.Sprintf("禁止复用现有 Web 登录回调路径 %q（LoginCallback 会自动消费 code 并清空地址栏）", raw),
			"请在飞书应用白名单登记独立的静态回执页路径（例如 /cli-auth/callback）")
	}
	return u.String(), nil
}

// ExchangeLarkCode 直连 pero-user 既有接口 GET /v1/oauth/lark/web?code=...&state=... 换取全新独立 sid 会话。
func (m *Manager) ExchangeLarkCode(ctx context.Context, profile config.Profile, code, state, accountAlias string) (*StoredCredential, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 4096 {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_oauth_code",
			"飞书授权码 code 为空或长度非法", "")
	}
	u, err := url.Parse(strings.TrimRight(profile.PeroUserURL, "/") + "/v1/oauth/lark/web")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := m.safeHTTPClient().Do(req)
	if err != nil {
		return nil, output.NewError(output.ExitError, "network", "oauth_exchange_failed",
			fmt.Sprintf("向身份服务换取令牌失败: %v", err), "")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var env struct {
		Code   int    `json:"code"`
		Reason string `json:"reason"`
		Msg    string `json:"msg"`
		Data   struct {
			Token string `json:"token"`
			User  struct {
				UserID   string `json:"user_id"`
				NickName string `json:"nick_name"`
			} `json:"user"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, output.NewError(output.ExitError, "upstream", "oauth_invalid_response",
			fmt.Sprintf("解析身份服务换码响应失败（HTTP %d）", resp.StatusCode), "")
	}
	if resp.StatusCode != http.StatusOK || env.Code != 0 || strings.TrimSpace(env.Data.Token) == "" {
		return nil, output.NewError(output.ExitAuth, "authentication", "oauth_exchange_rejected",
			fmt.Sprintf("身份服务拒绝换码（HTTP %d，code=%d，reason=%s，msg=%s）", resp.StatusCode, env.Code, env.Reason, env.Msg),
			"请确认授权码未过期且未被重复使用，然后重新发起登录")
	}

	nowUnix := m.now().Unix()
	claims, _ := ParseJWTClaimsUnsafe(env.Data.Token)
	userID := strings.TrimSpace(env.Data.User.UserID)
	displayName := strings.TrimSpace(env.Data.User.NickName)
	var sid, jti string
	var loginAt, issuedAt, expiresAt int64
	if claims != nil {
		if userID == "" {
			userID = claims.UserID
		}
		if displayName == "" {
			displayName = claims.NickName
		}
		sid = claims.SID
		jti = claims.JTI
		loginAt = claims.LoginAt
		issuedAt = claims.IssuedAt
		expiresAt = claims.Exp
	}
	if userID == "" {
		return nil, output.NewError(output.ExitAuth, "authentication", "missing_user_id",
			"身份服务签发的令牌缺少 userId", "")
	}
	if issuedAt == 0 {
		issuedAt = nowUnix
	}
	if loginAt == 0 {
		loginAt = issuedAt
	}
	if expiresAt == 0 {
		expiresAt = issuedAt + int64(DefaultTokenLifetime.Seconds())
	}
	account := strings.TrimSpace(accountAlias)
	if account == "" {
		account = userID
	}
	return &StoredCredential{
		SchemaVersion: 1,
		Account:       account,
		UserID:        userID,
		DisplayName:   displayName,
		Source:        SourceFromProfile(profile),
		Token:         env.Data.Token,
		SID:           sid,
		JTI:           jti,
		Generation:    1,
		LoginAt:       loginAt,
		IssuedAt:      issuedAt,
		ExpiresAt:     expiresAt,
	}, nil
}

func pendingRemoteKey(source IdentitySource) string {
	return "pending_remote_" + source.SourceID()
}

// StartRemoteLogin 启动静态回执页 OAuth 授权（默认自动尝试启用端到端加密中转槽，不可用时自动降级手动回执）。
func (m *Manager) StartRemoteLogin(profile config.Profile, remoteCallbackURL, accountAlias string, includeQR bool) (*RemoteStartResult, error) {
	return m.StartRemoteLoginWithOptions(context.Background(), profile, remoteCallbackURL, accountAlias, includeQR, true)
}

// StartRemoteLoginWithOptions 启动静态回执页 OAuth 授权；allowRelay=true 时优先在宿主创建 5 分钟端到端加密中转槽。
func (m *Manager) StartRemoteLoginWithOptions(ctx context.Context, profile config.Profile, remoteCallbackURL, accountAlias string, includeQR, allowRelay bool) (*RemoteStartResult, error) {
	if strings.TrimSpace(remoteCallbackURL) == "" {
		remoteCallbackURL = strings.TrimSpace(profile.RemoteCallbackURL)
	}
	if remoteCallbackURL == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "remote_callback_missing",
			"未配置独立静态回执页地址（remoteCallbackUrl）",
			"请传入 --remote-callback-url <已登记的静态回执页 URL>，或通过 perohub-cli config pin --remote-callback-url 配置")
	}
	validatedCB, err := ValidateRemoteCallbackURL(remoteCallbackURL, profile.AllowInsecureHTTP)
	if err != nil {
		return nil, err
	}

	var (
		state               string
		relayID             string
		relayOrigin         string
		relayPollSecret     string
		relayPrivKeyB64     string
		relayTTL            = PendingStateTTL
		relayEnabled        bool
		relayFallbackReason string
	)
	if allowRelay {
		privRaw, pubRaw, kErr := GenerateRelayKeyPair()
		if kErr != nil {
			relayFallbackReason = "relay_keygen_failed"
		} else {
			// nonce 使用 16 字节（128-bit 熵，22 字符 base64url）让完整 state=r1.<relayId>.<nonce> 保持紧凑，
			// pollSecret 仅通过 POST body 传输，继续保持 32 字节（256-bit 熵）。
			nonce, nErr := RandomToken(16)
			pollSecret, pErr := RandomState()
			if nErr != nil || pErr != nil {
				relayFallbackReason = "relay_entropy_failed"
			} else {
				origin := relayBaseOrigin(validatedCB, profile.HostWebOrigin)
				rid, expSec, rErr := m.createRelaySlotWithRetry(ctx, origin, pubRaw, nonce, pollSecret)
				if rErr == nil && rid != "" {
					relayID = rid
					relayOrigin = origin
					relayPollSecret = pollSecret
					relayPrivKeyB64 = base64.RawURLEncoding.EncodeToString(privRaw)
					state = RelayStatePrefix + rid + "." + nonce
					relayEnabled = true
					if expSec > 0 && time.Duration(expSec)*time.Second < relayTTL {
						relayTTL = time.Duration(expSec) * time.Second
					}
				} else {
					relayFallbackReason = classifyRelayCreateError(rErr)
				}
			}
		}
	}
	if state == "" {
		state, err = RandomState()
		if err != nil {
			return nil, err
		}
	}

	authURL, err := BuildFeishuAuthURL(profile, validatedCB, state)
	if err != nil {
		return nil, err
	}

	now := m.now()
	pending := PendingRemoteState{
		State:             state,
		AccountAlias:      strings.TrimSpace(accountAlias),
		Source:            SourceFromProfile(profile),
		RemoteCallbackURL: validatedCB,
		RelayID:           relayID,
		RelayOrigin:       relayOrigin,
		RelayPollSecret:   relayPollSecret,
		RelayPrivKey:      relayPrivKeyB64,
		CreatedAt:         now.Unix(),
		ExpiresAt:         now.Add(relayTTL).Unix(),
	}
	data, err := json.MarshalIndent(pending, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := m.Store.Backend.Write(pendingRemoteKey(pending.Source), data); err != nil {
		return nil, err
	}

	var qr string
	if includeQR {
		qr, _ = RenderQRCodeText(authURL)
	}
	hint := state
	if len(hint) > 12 {
		hint = hint[:12] + "..."
	}
	instructions := "请在浏览器或手机飞书打开授权链接，将独立回执页展示的一次性回执通过 stdin 提交给 perohub-cli auth login --complete-stdin（严禁粘贴 JWT 令牌）"
	if relayEnabled {
		instructions = "请在浏览器或手机飞书打开授权链接并点击同意授权，随后运行 perohub-cli auth login --wait 即可全自动完成登录（无需复制回执）；若自动回传失败可改用 --complete-stdin 提交回执"
	}
	return &RemoteStartResult{
		AuthURL:             authURL,
		RemoteCallbackURL:   validatedCB,
		RelayEnabled:        relayEnabled,
		RelayFallbackReason: relayFallbackReason,
		StateHint:           hint,
		ExpiresAt:           time.Unix(pending.ExpiresAt, 0).UTC().Format(time.RFC3339),
		QRText:              qr,
		Instructions:        instructions,
	}, nil
}

// WaitRelayLogin 轮询已创建的端到端加密中转槽，自动解密回执并向 pero-user 换取独立 CLI 会话。
func (m *Manager) WaitRelayLogin(ctx context.Context, profile config.Profile, saveToStore bool) (*StoredCredential, error) {
	source := SourceFromProfile(profile)
	key := pendingRemoteKey(source)
	rawPending, err := m.Store.Backend.Read(key)
	if err != nil {
		return nil, output.NewError(output.ExitAuth, "authentication", "no_pending_remote_login",
			"未找到待完成的登录状态（可能已过期或已被消费）",
			"请先执行 perohub-cli auth login 或 perohub-cli auth login --no-wait 重新发起授权")
	}
	var pending PendingRemoteState
	if err := json.Unmarshal(rawPending, &pending); err != nil {
		_ = m.Store.Backend.Delete(key)
		return nil, output.NewError(output.ExitAuth, "authentication", "invalid_pending_state",
			"本地待完成登录状态损坏", "请重新运行 perohub-cli auth login")
	}
	if pending.Source != source {
		return nil, output.NewError(output.ExitAuth, "authentication", "identity_source_mismatch",
			"待完成登录状态的身份源与当前 Profile 不匹配", "")
	}
	if pending.RelayID == "" || pending.RelayPollSecret == "" || pending.RelayPrivKey == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "relay_not_enabled",
			"本次登录未启用自动加密中转（当前环境可能不支持 /api/auth/cli-relay 或使用了 --manual）",
			"请将页面显示的 phcode_ 回执通过 stdin 提交给 perohub-cli auth login --complete-stdin")
	}
	privRaw, err := base64.RawURLEncoding.DecodeString(pending.RelayPrivKey)
	if err != nil {
		_ = m.Store.Backend.Delete(key)
		return nil, output.NewError(output.ExitAuth, "authentication", "invalid_pending_state",
			"本地中转私钥损坏", "请重新运行 perohub-cli auth login")
	}
	origin := pending.RelayOrigin
	if origin == "" {
		origin = relayBaseOrigin(pending.RemoteCallbackURL, profile.HostWebOrigin)
	}

	interval := m.RelayPollInterval
	if interval <= 0 {
		interval = DefaultRelayPollInterval
	}

	for {
		if m.now().Unix() > pending.ExpiresAt {
			_ = m.Store.Backend.Delete(key)
			return nil, output.NewError(output.ExitAuth, "authentication", "state_expired",
				"登录授权已超过有效期，已作废", "请重新运行 perohub-cli auth login")
		}
		payload, stillPending, pErr := m.PollRelaySlot(ctx, origin, pending.RelayID, pending.RelayPollSecret)
		if pErr != nil {
			if ce := output.AsCLIError(pErr); ce != nil && ce.Detail.Subtype == "relay_expired" {
				_ = m.Store.Backend.Delete(key)
			}
			return nil, pErr
		}
		if !stillPending && payload != nil {
			_ = m.Store.Backend.Delete(key)
			code, gotState, dErr := DecryptRelayPayload(privRaw, pending.RelayID, payload.EphPublicKey, payload.IV, payload.Ciphertext)
			if dErr != nil {
				return nil, dErr
			}
			if subtle.ConstantTimeCompare([]byte(gotState), []byte(pending.State)) != 1 {
				return nil, output.NewError(output.ExitAuth, "authentication", "state_mismatch",
					"自动回传回执的 state 与本次请求不匹配，已拒绝换码",
					"请重新运行 perohub-cli auth login")
			}
			cred, exErr := m.ExchangeLarkCode(ctx, profile, code, gotState, pending.AccountAlias)
			if exErr != nil {
				return nil, exErr
			}
			if saveToStore {
				if err := m.Store.Save(cred); err != nil {
					return nil, err
				}
			}
			return cred, nil
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, output.NewError(output.ExitAuth, "authentication", "login_timeout",
				"等待飞书授权超时或已取消", "若尚未过期可再次运行 perohub-cli auth login --wait，或重新执行 perohub-cli auth login")
		case <-timer.C:
		}
	}
}

// CompleteRemoteLogin 消费静态回执页返回的一次性回执，校验 state 与 TTL 后向 pero-user 换取独立 CLI 会话并落盘。
func (m *Manager) CompleteRemoteLogin(ctx context.Context, profile config.Profile, receiptRaw string) (*StoredCredential, error) {
	return m.CompleteRemoteLoginWithOptions(ctx, profile, receiptRaw, true)
}

// CompleteRemoteLoginWithOptions 消费静态回执页返回的一次性回执；saveToStore=false 时仅返回新签发凭据不落本机盘（供 handoff-export 使用）。
func (m *Manager) CompleteRemoteLoginWithOptions(ctx context.Context, profile config.Profile, receiptRaw string, saveToStore bool) (*StoredCredential, error) {
	source := SourceFromProfile(profile)
	key := pendingRemoteKey(source)
	rawPending, err := m.Store.Backend.Read(key)
	if err != nil {
		return nil, output.NewError(output.ExitAuth, "authentication", "no_pending_remote_login",
			"未找到待完成的登录状态（可能已过期或已被消费）",
			"请先执行 perohub-cli auth login 或 perohub-cli auth login --no-wait 重新发起授权")
	}
	// 一次性使用：无论后续校验是否通过，立即删除待消费 state。
	_ = m.Store.Backend.Delete(key)

	var pending PendingRemoteState
	if err := json.Unmarshal(rawPending, &pending); err != nil {
		return nil, output.NewError(output.ExitAuth, "authentication", "invalid_pending_state",
			"本地待完成登录状态损坏", "请重新运行 perohub-cli auth login 或 perohub-cli auth login --no-wait")
	}
	if pending.Source != source {
		return nil, output.NewError(output.ExitAuth, "authentication", "identity_source_mismatch",
			"待完成登录状态的身份源与当前 Profile 不匹配", "")
	}
	if m.now().Unix() > pending.ExpiresAt {
		return nil, output.NewError(output.ExitAuth, "authentication", "state_expired",
			"登录授权已超过 5 分钟有效期，已作废", "请重新运行 perohub-cli auth login 或 perohub-cli auth login --no-wait")
	}

	code, gotState, err := ParseRemoteReceipt(receiptRaw)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(pending.State)) != 1 {
		return nil, output.NewError(output.ExitAuth, "authentication", "state_mismatch",
			"登录回执的 state 与本次请求不匹配，已拒绝换码",
			"请重新运行 perohub-cli auth login 或 perohub-cli auth login --no-wait")
	}

	cred, err := m.ExchangeLarkCode(ctx, profile, code, gotState, pending.AccountAlias)
	if err != nil {
		return nil, err
	}
	if saveToStore {
		if err := m.Store.Save(cred); err != nil {
			return nil, err
		}
	}
	return cred, nil
}

// ParseRemoteReceipt 解析独立静态回执页输出的一次性回执（支持 phcode_...、JSON、URL 或 query 格式，严禁接收裸 JWT）。
func ParseRemoteReceipt(raw string) (code, state string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", output.NewError(output.ExitValidation, "validation", "empty_receipt", "登录回执为空", "")
	}
	// 明确拦截误粘贴的 JWT 令牌（三段 eyJ...），防止把浏览器会话错误导入
	if strings.HasPrefix(s, "eyJ") && strings.Count(s, ".") == 2 {
		return "", "", output.NewError(output.ExitValidation, "validation", "jwt_not_allowed_in_receipt",
			"检测到输入为 JWT 令牌而非一次性授权回执，已拒绝接收（禁止复用浏览器令牌）",
			"请提交独立静态回执页展示的一次性 code+state 回执，或使用 auth handoff-export + auth import")
	}
	if strings.HasPrefix(s, ReceiptPrefix) {
		dec, dErr := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, ReceiptPrefix))
		if dErr != nil {
			return "", "", output.NewError(output.ExitValidation, "validation", "invalid_receipt", "无法解码 phcode_ 回执", "")
		}
		s = strings.TrimSpace(string(dec))
	}
	if strings.HasPrefix(s, "{") {
		var obj struct {
			Code  string `json:"code"`
			State string `json:"state"`
		}
		if err := json.Unmarshal([]byte(s), &obj); err != nil {
			return "", "", output.NewError(output.ExitValidation, "validation", "invalid_receipt", "回执 JSON 格式错误", "")
		}
		code, state = strings.TrimSpace(obj.Code), strings.TrimSpace(obj.State)
	} else if strings.Contains(s, "://") {
		u, uErr := url.Parse(s)
		if uErr != nil {
			return "", "", output.NewError(output.ExitValidation, "validation", "invalid_receipt", "回调 URL 解析失败", "")
		}
		code, state = strings.TrimSpace(u.Query().Get("code")), strings.TrimSpace(u.Query().Get("state"))
	} else {
		vals, qErr := url.ParseQuery(strings.TrimPrefix(s, "?"))
		if qErr == nil {
			code, state = strings.TrimSpace(vals.Get("code")), strings.TrimSpace(vals.Get("state"))
		}
	}
	if code == "" || state == "" {
		return "", "", output.NewError(output.ExitValidation, "validation", "incomplete_receipt",
			"回执缺少必需的 code 或 state 字段", "")
	}
	return code, state, nil
}

// ImportHandoff 从 stdin 导入由本机 auth handoff-export 新签发的独立 CLI 会话，并在落盘前实时核验身份源与有效性。
func (m *Manager) ImportHandoff(ctx context.Context, profile config.Profile, rawJSON, accountAlias string) (*StoredCredential, error) {
	var env HandoffEnvelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &env); err != nil {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_handoff",
			"无法解析 handoff 会话 JSON（禁止直接粘贴裸浏览器 Token）",
			"请在本机运行 perohub-cli auth handoff-export 生成独立会话后经 stdin 管道导入")
	}
	if env.Kind != "perohub-cli-independent-handoff" || strings.TrimSpace(env.Token) == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_handoff",
			"handoff 载荷缺少独立会话标记或令牌", "")
	}
	expectedSource := SourceFromProfile(profile)
	if env.Source != expectedSource {
		return nil, output.NewError(output.ExitAuth, "authentication", "identity_source_mismatch",
			fmt.Sprintf("handoff 身份源（%s / %s）与当前 Profile（%s / %s）不一致，已拒绝导入",
				env.Source.HostOrigin, env.Source.PeroUserURL, expectedSource.HostOrigin, expectedSource.PeroUserURL), "")
	}
	uid, displayName, _, err := m.VerifySelf(ctx, profile, env.Token)
	if err != nil {
		return nil, err
	}
	claims, _ := ParseJWTClaimsUnsafe(env.Token)
	nowUnix := m.now().Unix()
	if uid == "" {
		uid = env.UserID
	}
	if displayName == "" {
		displayName = env.DisplayName
	}
	account := strings.TrimSpace(accountAlias)
	if account == "" {
		account = uid
	}
	cred := &StoredCredential{
		SchemaVersion: 1,
		Account:       account,
		UserID:        uid,
		DisplayName:   displayName,
		Source:        expectedSource,
		Token:         env.Token,
		SID:           env.SID,
		Generation:    1,
		IssuedAt:      nowUnix,
		ExpiresAt:     nowUnix + int64(DefaultTokenLifetime.Seconds()),
	}
	if claims != nil {
		if claims.SID != "" {
			cred.SID = claims.SID
		}
		if claims.JTI != "" {
			cred.JTI = claims.JTI
		}
		if claims.LoginAt > 0 {
			cred.LoginAt = claims.LoginAt
		}
		if claims.IssuedAt > 0 {
			cred.IssuedAt = claims.IssuedAt
		}
		if claims.Exp > 0 {
			cred.ExpiresAt = claims.Exp
		}
	}
	if err := m.Store.Save(cred); err != nil {
		return nil, err
	}
	return cred, nil
}

// createRelaySlotWithRetry 在创建加密中转槽时提供 8s 单次超时与 1 次瞬时故障重试，避免偶发抖动静默退回手动复制。
func (m *Manager) createRelaySlotWithRetry(ctx context.Context, origin string, pubRaw []byte, nonce, pollSecret string) (string, int, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		createCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		rid, expSec, err := m.CreateRelaySlot(createCtx, origin, pubRaw, nonce, pollSecret)
		cancel()
		if err == nil && rid != "" {
			return rid, expSec, nil
		}
		lastErr = err
		var httpErr *relayHTTPError
		if errors.As(err, &httpErr) && !httpErr.retryable() {
			break
		}
		if ctx.Err() != nil || attempt == 1 {
			break
		}
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", 0, ctx.Err()
		case <-timer.C:
		}
	}
	return "", 0, lastErr
}

func classifyRelayCreateError(err error) string {
	if err == nil {
		return "relay_create_empty_id"
	}
	var httpErr *relayHTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("relay_create_http_%d", httpErr.status)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "relay_create_timeout"
	}
	if strings.Contains(err.Error(), "invalid response") {
		return "relay_create_invalid_response"
	}
	return "relay_create_network_error"
}

// RandomToken 生成指定字节数的密码学随机 base64url 字符串。
func RandomToken(numBytes int) (string, error) {
	if numBytes <= 0 {
		numBytes = 32
	}
	b := make([]byte, numBytes)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", errors.New("生成随机 state 失败")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RandomState 生成 32 字节密码学随机 base64url 字符串。
func RandomState() (string, error) {
	return RandomToken(32)
}
