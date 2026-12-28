package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

const (
	DefaultTokenLifetime  = 4 * time.Hour
	MaxTokenLifetime      = 30 * 24 * time.Hour
	RenewLead             = 30 * time.Minute
	MinRenewableLifetime  = 2 * time.Minute
	DefaultConflictWait      = 4 * time.Second
	DefaultConflictPoll      = 100 * time.Millisecond
	DefaultRelayPollInterval = 1500 * time.Millisecond
)

// Manager 负责独立 CLI 会话的读取、跨进程加锁安全续期、登出与本人身份复核。
// 注意：本包仅直连 pero-user 的既有端点（/v1/oauth/lark/web、/v1/oauth/renew、/v1/oauth/logout、/v1/user），
// 绝不接触业务接口，也不要求 pero-user 或宿主 API 新增任何接口。
type Manager struct {
	Store             *CredentialStore
	HTTPClient        *http.Client
	Now               func() time.Time
	ConflictWait      time.Duration
	ConflictPoll      time.Duration
	RelayPollInterval time.Duration
}

// NewManager 创建认证管理器。
func NewManager(store *CredentialStore, client *http.Client) *Manager {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Manager{
		Store:             store,
		HTTPClient:        client,
		Now:               time.Now,
		ConflictWait:      DefaultConflictWait,
		ConflictPoll:      DefaultConflictPoll,
		RelayPollInterval: DefaultRelayPollInterval,
	}
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) safeHTTPClient() *http.Client {
	base := m.HTTPClient
	if base == nil {
		base = &http.Client{Timeout: 15 * time.Second}
	}
	cp := *base
	// 禁止自动重定向，防止 Bearer 令牌被跨源转发。
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cp
}

// EnsureValidToken 在每次认证请求前重新校验本地凭据版本；接近过期时走跨进程排他锁 + Double-Checked Locking 安全续期。
// 任何可能已发生轮换但本地未能持久化新令牌的场景一律 fail-closed，绝不继续发送旧 jti（避免触发 pero-user DeleteSession）。
func (m *Manager) EnsureValidToken(ctx context.Context, profile config.Profile, explicitAccount string) (*StoredCredential, error) {
	source := SourceFromProfile(profile)
	seen, err := m.Store.Resolve(source, explicitAccount)
	if err != nil {
		return nil, err
	}
	if seen.Invalidated || strings.TrimSpace(seen.Token) == "" {
		reason := seen.InvalidReason
		if reason == "" {
			reason = "credential_invalidated"
		}
		return nil, output.NewError(output.ExitAuth, "authentication", reason,
			"本地会话已标记作废，已阻止复用旧令牌以防整条会话被吊销",
			"请重新执行 perohub-cli auth login 建立新的独立会话")
	}

	now := m.now().Unix()
	if seen.ExpiresAt > 0 && now >= seen.ExpiresAt {
		return nil, output.NewError(output.ExitAuth, "authentication", "token_expired",
			"当前 CLI 会话令牌已过期",
			"请重新执行 perohub-cli auth login 建立新的独立会话")
	}

	if !needsRenew(seen, now) {
		return seen, nil
	}

	lock, lErr := AcquireProcessLock(m.Store.LockPath(source, seen.Account))
	if lErr != nil {
		return nil, output.NewError(output.ExitError, "authentication", "renew_lock_failed",
			fmt.Sprintf("获取续期跨进程锁失败: %v", lErr), "")
	}
	locked := true
	releaseLock := func() {
		if locked {
			_ = lock.Release()
			locked = false
		}
	}
	defer releaseLock()

	// Double-Check：抢到锁后重读磁盘，若兄弟进程已完成轮换则直接复用新令牌。
	latest, rErr := m.Store.Resolve(source, seen.Account)
	if rErr != nil {
		return nil, rErr
	}
	if latest.Invalidated || strings.TrimSpace(latest.Token) == "" {
		return nil, output.NewError(output.ExitAuth, "authentication", "credential_invalidated",
			"会话已被兄弟进程标记作废，请重新登录", "请运行 perohub-cli auth login")
	}
	if latest.Generation > seen.Generation || latest.Token != seen.Token || (latest.JTI != "" && latest.JTI != seen.JTI) {
		if latest.ExpiresAt > 0 && m.now().Unix() >= latest.ExpiresAt {
			return nil, output.NewError(output.ExitAuth, "authentication", "token_expired",
				"当前 CLI 会话令牌已过期", "请运行 perohub-cli auth login")
		}
		return latest, nil
	}
	if !needsRenew(latest, m.now().Unix()) {
		return latest, nil
	}

	renewed, status, reason, callErr := m.callRenew(ctx, profile, latest.Token)
	if callErr != nil {
		// 续期请求发生网络超时或连接中断：无法确认服务端是否已完成 jti 轮换。
		// 严格 fail-closed：作废本地旧令牌，禁止继续携带可能已作废的旧 jti 发业务请求。
		m.invalidateLocal(latest, "renew_ambiguous_network")
		return nil, output.NewError(output.ExitAuth, "authentication", "renew_ambiguous_network",
			fmt.Sprintf("令牌续期过程中网络中断或超时（%v），为防止旧 jti 触发整条会话吊销，已作废本地凭据", callErr),
			"请重新执行 perohub-cli auth login 建立新的独立会话")
	}

	switch {
	case status == http.StatusOK && renewed != nil:
		updated := buildUpdatedCredential(latest, renewed.Token, renewed.ExpiresIn, m.now().Unix())
		if saveErr := m.Store.Save(updated); saveErr != nil {
			// 服务端已完成轮换但本地写盘失败：绝不能把旧令牌留在磁盘或返回给调用方！
			_ = m.Store.Delete(source, latest.Account)
			return nil, output.NewError(output.ExitAuth, "authentication", "renew_persist_failed",
				fmt.Sprintf("令牌已在身份服务轮换，但本地持久化失败（%v），已清理旧凭据防止触发会话吊销", saveErr),
				"请检查磁盘空间或凭据目录权限后重新执行 perohub-cli auth login")
		}
		return updated, nil

	case status == http.StatusConflict && reason == "ALREADY_RENEWED":
		// 另一个进程在宽限期内已完成续期：释放锁后短轮询磁盘等待新令牌，超时则 fail-closed 绝不复用旧 jti。
		releaseLock()
		if newer := m.waitForNewerToken(source, latest.Account, latest.Token, latest.Generation); newer != nil {
			return newer, nil
		}
		m.invalidateLocal(latest, "renew_conflict")
		return nil, output.NewError(output.ExitAuth, "authentication", "renew_conflict",
			"检测到并发续期冲突（ALREADY_RENEWED），但等待时间内未读取到新令牌，已禁止继续复用旧令牌",
			"请重新执行 perohub-cli auth login 建立新的独立会话")

	case status == http.StatusUnauthorized:
		_ = m.Store.Delete(source, latest.Account)
		sub := "session_revoked"
		if reason == "TOKEN_EXPIRED" {
			sub = "token_expired"
		}
		return nil, output.NewError(output.ExitAuth, "authentication", sub,
			fmt.Sprintf("身份服务拒绝续期（HTTP 401，reason=%s），会话已失效", reason),
			"请重新执行 perohub-cli auth login")

	default:
		// 503 SESSION_STORE_UNAVAILABLE 或其他上游异常：不误删会话，但若无法安全确认则报错。
		return nil, output.NewError(output.ExitError, "upstream", "session_store_unavailable",
			fmt.Sprintf("身份服务续期暂不可用（HTTP %d，reason=%s）", status, reason),
			"请稍后重试；如持续失败请重新执行 perohub-cli auth login")
	}
}

func needsRenew(cred *StoredCredential, nowUnix int64) bool {
	if cred.ExpiresAt <= 0 {
		return false
	}
	lifetime := time.Duration(cred.ExpiresAt-cred.IssuedAt) * time.Second
	if cred.IssuedAt <= 0 || lifetime <= 0 {
		lifetime = DefaultTokenLifetime
	}
	// 接近 30 天会话封顶的极短生命周期令牌不再反复续期（与 identitySession.ts 对齐）
	if lifetime < MinRenewableLifetime {
		return false
	}
	threshold := RenewLead
	if half := lifetime / 2; half < threshold {
		threshold = half
	}
	remaining := time.Duration(cred.ExpiresAt-nowUnix) * time.Second
	return remaining <= threshold
}

type renewResponseData struct {
	Token     string `json:"token"`
	ExpiresIn int64  `json:"expires_in"`
}

func (m *Manager) callRenew(ctx context.Context, profile config.Profile, token string) (*renewResponseData, int, string, error) {
	endpoint := strings.TrimRight(profile.PeroUserURL, "/") + "/v1/oauth/renew"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return nil, 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := m.safeHTTPClient().Do(req)
	if err != nil {
		return nil, 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, resp.StatusCode, "", err
	}
	var env struct {
		Code   int               `json:"code"`
		Reason string            `json:"reason"`
		Msg    string            `json:"msg"`
		Data   renewResponseData `json:"data"`
	}
	_ = json.Unmarshal(body, &env)
	if resp.StatusCode == http.StatusOK && env.Code == 0 && strings.TrimSpace(env.Data.Token) != "" {
		return &env.Data, resp.StatusCode, env.Reason, nil
	}
	return nil, resp.StatusCode, env.Reason, nil
}

func (m *Manager) waitForNewerToken(source IdentitySource, account, oldToken string, oldGen int64) *StoredCredential {
	wait := m.ConflictWait
	if wait <= 0 {
		wait = DefaultConflictWait
	}
	poll := m.ConflictPoll
	if poll <= 0 {
		poll = DefaultConflictPoll
	}
	deadline := time.Now().Add(wait)
	for {
		latest, err := m.Store.Resolve(source, account)
		if err == nil && !latest.Invalidated && latest.Token != "" && (latest.Token != oldToken || latest.Generation > oldGen) {
			return latest
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(poll)
	}
}

func (m *Manager) invalidateLocal(cred *StoredCredential, reason string) {
	cp := *cred
	cp.Token = ""
	cp.Invalidated = true
	cp.InvalidReason = reason
	if err := m.Store.Save(&cp); err != nil {
		_ = m.Store.Delete(cred.Source, cred.Account)
	}
}

func buildUpdatedCredential(prev *StoredCredential, newToken string, expiresIn int64, nowUnix int64) *StoredCredential {
	claims, _ := ParseJWTClaimsUnsafe(newToken)
	updated := *prev
	updated.Token = newToken
	updated.Generation = prev.Generation + 1
	updated.IssuedAt = nowUnix
	updated.Invalidated = false
	updated.InvalidReason = ""
	if expiresIn > 0 {
		dur := time.Duration(expiresIn) * time.Second
		if dur > MaxTokenLifetime {
			dur = MaxTokenLifetime
		}
		updated.ExpiresAt = nowUnix + int64(dur.Seconds())
	}
	if claims != nil {
		if claims.JTI != "" {
			updated.JTI = claims.JTI
		}
		if claims.SID != "" {
			updated.SID = claims.SID
		}
		if claims.LoginAt > 0 {
			updated.LoginAt = claims.LoginAt
		}
		if claims.Exp > 0 && updated.ExpiresAt == 0 {
			updated.ExpiresAt = claims.Exp
		}
		if claims.NickName != "" {
			updated.DisplayName = claims.NickName
		}
		if claims.UserID != "" && updated.UserID == "" {
			updated.UserID = claims.UserID
		}
	}
	if updated.ExpiresAt == 0 {
		updated.ExpiresAt = nowUnix + int64(DefaultTokenLifetime.Seconds())
	}
	return &updated
}

// VerifySelf 调用 pero-user 的 GET /v1/user 实时核验令牌有效性与用户基础资料。
func (m *Manager) VerifySelf(ctx context.Context, profile config.Profile, token string) (userID, displayName string, statusCode int, err error) {
	endpoint := strings.TrimRight(profile.PeroUserURL, "/") + "/v1/user"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := m.safeHTTPClient().Do(req)
	if err != nil {
		return "", "", 0, output.NewError(output.ExitError, "network", "pero_user_unreachable",
			fmt.Sprintf("无法连接身份服务 %s: %v", profile.PeroUserURL, err), "")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode == http.StatusUnauthorized {
		return "", "", resp.StatusCode, output.NewError(output.ExitAuth, "authentication", "token_invalid",
			"身份服务拒绝当前令牌（HTTP 401）", "请重新执行 perohub-cli auth login")
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", resp.StatusCode, output.NewError(output.ExitError, "upstream", "pero_user_error",
			fmt.Sprintf("身份服务返回 HTTP %d", resp.StatusCode), "")
	}
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err == nil {
		if env.Code != 0 && env.Data == nil {
			return "", "", resp.StatusCode, output.NewError(output.ExitAuth, "authentication", "token_invalid",
				fmt.Sprintf("身份服务校验失败（code=%d）", env.Code), "请重新执行 perohub-cli auth login")
		}
		if env.Data != nil {
			userID = extractString(env.Data, "user_id", "userId", "id", "ID")
			displayName = extractString(env.Data, "nick_name", "displayName", "name", "NickName")
		}
	}
	if claims, cErr := ParseJWTClaimsUnsafe(token); cErr == nil {
		if userID == "" {
			userID = claims.UserID
		}
		if displayName == "" {
			displayName = claims.NickName
		}
	}
	return userID, displayName, resp.StatusCode, nil
}

// Logout 通知 pero-user 撤销当前 CLI 独立会话并删除本地凭据。
func (m *Manager) Logout(ctx context.Context, profile config.Profile, explicitAccount string) (string, error) {
	source := SourceFromProfile(profile)
	cred, err := m.Store.Resolve(source, explicitAccount)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(cred.Token) != "" {
		endpoint := strings.TrimRight(profile.PeroUserURL, "/") + "/v1/oauth/logout"
		req, rErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
		if rErr == nil {
			req.Header.Set("Authorization", "Bearer "+cred.Token)
			resp, dErr := m.safeHTTPClient().Do(req)
			if dErr == nil {
				_ = resp.Body.Close()
			}
		}
	}
	if err := m.Store.Delete(source, cred.Account); err != nil {
		return "", err
	}
	return cred.Account, nil
}

func extractString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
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
