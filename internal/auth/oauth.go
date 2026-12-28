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
	"net"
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

// PendingRemoteState 保存在本地凭据命名空间中，用于远程 OpenChamber 两步授权校验 state。
type PendingRemoteState struct {
	State             string         `json:"state"`
	AccountAlias      string         `json:"accountAlias,omitempty"`
	Source            IdentitySource `json:"source"`
	RemoteCallbackURL string         `json:"remoteCallbackUrl"`
	CreatedAt         int64          `json:"createdAt"`
	ExpiresAt         int64          `json:"expiresAt"`
}

// RemoteStartResult 返回给用户/Agent 的远程授权启动指引。
type RemoteStartResult struct {
	AuthURL           string `json:"authUrl"`
	RemoteCallbackURL string `json:"remoteCallbackUrl"`
	StateHint         string `json:"stateHint"`
	ExpiresAt         string `json:"expiresAt"`
	QRText            string `json:"qrText,omitempty"`
	Instructions      string `json:"instructions"`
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
			"请在飞书应用白名单登记独立的静态回执页路径（例如 /cli-auth/callback），或使用 SSH 端口转发 + 本机回环回调")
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

// LoginLoopback 在本机启动一次性回环 HTTP 回调监听并完成独立 CLI 会话登录。
func (m *Manager) LoginLoopback(ctx context.Context, profile config.Profile, accountAlias string, saveToStore bool, onReady func(authURL string)) (*StoredCredential, error) {
	redirectURI := strings.TrimSpace(profile.CLIRedirectURI)
	if redirectURI == "" {
		redirectURI = fmt.Sprintf("http://127.0.0.1:%d/callback", config.DefaultLoopbackPort)
	}
	u, err := url.Parse(redirectURI)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_loopback_uri",
			fmt.Sprintf("本机回环回调地址必须指向 127.0.0.1 或 localhost，当前为 %q", redirectURI), "")
	}
	listenAddr := u.Host
	if u.Port() == "" {
		listenAddr = net.JoinHostPort(u.Hostname(), "0")
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, output.NewError(output.ExitError, "network", "loopback_bind_failed",
			fmt.Sprintf("无法监听回环回调端口 %s: %v", listenAddr, err),
			"请确认端口未被占用，或在远程环境下改用 perohub-cli auth login --remote --no-wait")
	}
	defer ln.Close()

	// 若端口为 0，则将实际分配端口回写到 redirectURI（方便自动化测试）
	if u.Port() == "" || u.Port() == "0" {
		_, actualPort, _ := net.SplitHostPort(ln.Addr().String())
		u.Host = net.JoinHostPort(u.Hostname(), actualPort)
		redirectURI = u.String()
	}

	state, err := RandomState()
	if err != nil {
		return nil, err
	}
	authURL, err := BuildFeishuAuthURL(profile, redirectURI, state)
	if err != nil {
		return nil, err
	}

	type cbResult struct {
		code string
		err  error
	}
	ch := make(chan cbResult, 1)

	mux := http.NewServeMux()
	callbackPath := u.Path
	if callbackPath == "" {
		callbackPath = "/callback"
	}
	mux.HandleFunc(callbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errCode := q.Get("error"); errCode != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Perohub CLI 登录未完成：飞书授权已取消。请关闭此页面。"))
			select {
			case ch <- cbResult{err: output.NewError(output.ExitAuth, "authentication", "feishu_denied", "飞书授权被取消或拒绝", "")}:
			default:
			}
			return
		}
		gotState := q.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Perohub CLI 登录失败：state 校验不通过。请重新发起登录。"))
			select {
			case ch <- cbResult{err: output.NewError(output.ExitAuth, "authentication", "state_mismatch", "OAuth 回调 state 校验失败", "")}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Perohub CLI 登录失败：缺少 code 参数。"))
			select {
			case ch <- cbResult{err: output.NewError(output.ExitAuth, "authentication", "missing_code", "OAuth 回调缺少 code 参数", "")}:
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!doctype html><html><body><h3>Perohub CLI 授权已接收</h3><p>可以关闭此标签页并返回终端。</p></body></html>"))
		select {
		case ch <- cbResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if onReady != nil {
		onReady(authURL)
	}

	select {
	case <-ctx.Done():
		return nil, output.NewError(output.ExitAuth, "authentication", "login_timeout",
			"等待飞书回调超时或已取消", "请重新运行 perohub-cli auth login")
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		cred, err := m.ExchangeLarkCode(ctx, profile, res.code, state, accountAlias)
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
}

func pendingRemoteKey(source IdentitySource) string {
	return "pending_remote_" + source.SourceID()
}

// StartRemoteLogin 启动远程 OpenChamber 两步授权：保存一次性 state 并生成飞书授权链接与二维码。
func (m *Manager) StartRemoteLogin(profile config.Profile, remoteCallbackURL, accountAlias string, includeQR bool) (*RemoteStartResult, error) {
	if strings.TrimSpace(remoteCallbackURL) == "" {
		remoteCallbackURL = strings.TrimSpace(profile.RemoteCallbackURL)
	}
	if remoteCallbackURL == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "remote_callback_missing",
			"未配置远程独立静态回执页地址（remoteCallbackUrl）",
			"请传入 --remote-callback-url <已登记的静态回执页 URL>，或改用 SSH 端口转发 + 本机回环回调 / auth handoff-export + auth import")
	}
	validatedCB, err := ValidateRemoteCallbackURL(remoteCallbackURL, profile.AllowInsecureHTTP)
	if err != nil {
		return nil, err
	}
	state, err := RandomState()
	if err != nil {
		return nil, err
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
		CreatedAt:         now.Unix(),
		ExpiresAt:         now.Add(PendingStateTTL).Unix(),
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
	if len(hint) > 8 {
		hint = hint[:8] + "..."
	}
	return &RemoteStartResult{
		AuthURL:           authURL,
		RemoteCallbackURL: validatedCB,
		StateHint:         hint,
		ExpiresAt:         time.Unix(pending.ExpiresAt, 0).UTC().Format(time.RFC3339),
		QRText:            qr,
		Instructions:      "请在浏览器或手机飞书打开授权链接，将独立回执页展示的一次性回执通过 stdin 提交给 perohub-cli auth login --complete-stdin（严禁粘贴 JWT 令牌）",
	}, nil
}

// CompleteRemoteLogin 消费远程静态回执页返回的一次性回执，校验 state 与 TTL 后向 pero-user 换取独立 CLI 会话。
func (m *Manager) CompleteRemoteLogin(ctx context.Context, profile config.Profile, receiptRaw string) (*StoredCredential, error) {
	source := SourceFromProfile(profile)
	key := pendingRemoteKey(source)
	rawPending, err := m.Store.Backend.Read(key)
	if err != nil {
		return nil, output.NewError(output.ExitAuth, "authentication", "no_pending_remote_login",
			"未找到待完成的远程登录状态（可能已过期或已被消费）",
			"请先执行 perohub-cli auth login --remote --no-wait 重新发起授权")
	}
	// 一次性使用：无论后续校验是否通过，立即删除待消费 state。
	_ = m.Store.Backend.Delete(key)

	var pending PendingRemoteState
	if err := json.Unmarshal(rawPending, &pending); err != nil {
		return nil, output.NewError(output.ExitAuth, "authentication", "invalid_pending_state",
			"本地待完成登录状态损坏", "请重新运行 perohub-cli auth login --remote --no-wait")
	}
	if pending.Source != source {
		return nil, output.NewError(output.ExitAuth, "authentication", "identity_source_mismatch",
			"待完成登录状态的身份源与当前 Profile 不匹配", "")
	}
	if m.now().Unix() > pending.ExpiresAt {
		return nil, output.NewError(output.ExitAuth, "authentication", "state_expired",
			"远程登录授权已超过 5 分钟有效期，已作废", "请重新运行 perohub-cli auth login --remote --no-wait")
	}

	code, gotState, err := ParseRemoteReceipt(receiptRaw)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(pending.State)) != 1 {
		return nil, output.NewError(output.ExitAuth, "authentication", "state_mismatch",
			"远程登录回执的 state 与本次请求不匹配，已拒绝换码",
			"请重新运行 perohub-cli auth login --remote --no-wait")
	}

	cred, err := m.ExchangeLarkCode(ctx, profile, code, gotState, pending.AccountAlias)
	if err != nil {
		return nil, err
	}
	if err := m.Store.Save(cred); err != nil {
		return nil, err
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

// RandomState 生成 32 字节密码学随机 base64url 字符串。
func RandomState() (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", errors.New("生成随机 state 失败")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
