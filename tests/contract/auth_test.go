package contract_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peroperogames/perohub-cli/internal/auth"
	"github.com/peroperogames/perohub-cli/internal/cli"
	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

func TestAuthConcurrentRenewSingleCall(t *testing.T) {
	var renewCalls atomic.Int32
	now := time.Now().Unix()
	newJWT := makeTestJWT("281", "张三", "sid-1", "jti-2", now, now+14400)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/oauth/renew" {
			renewCalls.Add(1)
			time.Sleep(60 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"token": newJWT, "expires_in": 14400},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	// 距离过期只剩 10 分钟（小于 30 分钟续期窗口）
	env.seedCredential("281", "281", "张三", "sid-1", "jti-1", now-13800, now+600)

	store := auth.NewCredentialStore(env.credDir)
	mgr := auth.NewManager(store, srv.Client())

	const workers = 6
	var wg sync.WaitGroup
	tokens := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cred, err := mgr.EnsureValidToken(context.Background(), env.profile, "281")
			errs[idx] = err
			if cred != nil {
				tokens[idx] = cred.Token
			}
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d unexpected err: %v", i, err)
		}
		if tokens[i] != newJWT {
			t.Fatalf("worker %d got stale token", i)
		}
	}
	if got := renewCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 renew HTTP call under cross-process lock, got %d", got)
	}
}

func TestAuthRenew409ConflictFailClosedPreventsJtiReuse(t *testing.T) {
	now := time.Now().Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/oauth/renew" {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":   409,
				"reason": "ALREADY_RENEWED",
				"msg":    "token already renewed",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.seedCredential("281", "281", "张三", "sid-1", "jti-old", now-13800, now+600)

	store := auth.NewCredentialStore(env.credDir)
	mgr := auth.NewManager(store, srv.Client())
	mgr.ConflictWait = 250 * time.Millisecond
	mgr.ConflictPoll = 30 * time.Millisecond

	_, err := mgr.EnsureValidToken(context.Background(), env.profile, "281")
	ce := output.AsCLIError(err)
	if ce == nil || ce.ExitCode != output.ExitAuth || ce.Detail.Subtype != "renew_conflict" {
		t.Fatalf("expected ExitAuth/renew_conflict, got %+v", ce)
	}

	// 二次调用时必须看到本地已标记作废，绝不再拿着旧 jti 发起任何网络请求！
	_, err2 := mgr.EnsureValidToken(context.Background(), env.profile, "281")
	ce2 := output.AsCLIError(err2)
	if ce2 == nil || ce2.ExitCode != output.ExitAuth || ce2.Detail.Subtype != "renew_conflict" {
		t.Fatalf("expected fail-closed invalidated credential on second call, got %+v", ce2)
	}
}

type failingWriteBackend struct {
	inner     auth.StoreBackend
	failWrite atomic.Bool
}

func (f *failingWriteBackend) Read(key string) ([]byte, error)       { return f.inner.Read(key) }
func (f *failingWriteBackend) Delete(key string) error               { return f.inner.Delete(key) }
func (f *failingWriteBackend) ListKeys(prefix string) ([]string, error) { return f.inner.ListKeys(prefix) }
func (f *failingWriteBackend) Write(key string, data []byte) error {
	if f.failWrite.Load() {
		return errors.New("simulated disk full")
	}
	return f.inner.Write(key, data)
}

func TestAuthRenewPersistFailureDeletesStaleToken(t *testing.T) {
	now := time.Now().Unix()
	newJWT := makeTestJWT("281", "张三", "sid-1", "jti-rotated", now, now+14400)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"token": newJWT, "expires_in": 14400},
		})
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.seedCredential("281", "281", "张三", "sid-1", "jti-old", now-13800, now+600)

	fb := &failingWriteBackend{inner: &auth.FileStoreBackend{Dir: env.credDir}}
	fb.failWrite.Store(true)
	store := &auth.CredentialStore{Dir: env.credDir, Backend: fb}
	mgr := auth.NewManager(store, srv.Client())

	_, err := mgr.EnsureValidToken(context.Background(), env.profile, "281")
	ce := output.AsCLIError(err)
	if ce == nil || ce.ExitCode != output.ExitAuth || ce.Detail.Subtype != "renew_persist_failed" {
		t.Fatalf("expected renew_persist_failed, got %+v", ce)
	}

	// 旧凭据必须已经被删除，绝不可残留导致后续请求触发 DeleteSession
	_, resolveErr := store.Resolve(auth.SourceFromProfile(env.profile), "281")
	if resolveErr == nil {
		t.Fatalf("expected old credential to be deleted after persist failure")
	}
}

func TestAuthSharedHostMultiAccountFailClosed(t *testing.T) {
	now := time.Now().Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "00000000-0000-0000-0000-000000000001", "userId": "281", "displayName": "张三",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	env.seedCredential("281", "281", "张三", "sid-a", "jti-a", now, now+14400)
	env.seedCredential("282", "282", "李四", "sid-b", "jti-b", now, now+14400)

	// 未传 --account 时必须 fail-closed 拒绝猜测！
	code, _, stderr := env.runCLI("", "whoami")
	if code != output.ExitAuth {
		t.Fatalf("expected exit %d on ambiguous multi-account, got %d: %s", output.ExitAuth, code, stderr)
	}
	errEnv := decodeMap(t, stderr)
	errObj := errEnv["error"].(map[string]any)
	if errObj["subtype"] != "ambiguous_account" {
		t.Fatalf("expected ambiguous_account, got %v", errObj["subtype"])
	}

	// 显式指定 --account 281 后成功放行
	code, stdout, stderr := env.runCLI("", "--account", "281", "whoami")
	if code != output.ExitOK {
		t.Fatalf("expected exit 0 with explicit --account, got %d: %s", code, stderr)
	}
	okEnv := decodeMap(t, stdout)
	if okEnv["ok"] != true {
		t.Fatalf("expected ok=true, got %v", okEnv)
	}
}

func TestAuthRemoteOpenChamberFlowAndGuards(t *testing.T) {
	now := time.Now().Unix()
	issuedJWT := makeTestJWT("305", "美术同事", "sid-remote-1", "jti-remote-1", now, now+14400)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/oauth/lark/web" && r.URL.Query().Get("code") == "feishu_once_code" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"token": issuedJWT,
					"user":  map[string]any{"user_id": "305", "nick_name": "美术同事"},
				},
			})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()

	// 1. 严禁复用现有 Web /auth/callback（LoginCallback.tsx 会自动消费 code）
	code, _, stderr := env.runCLI("", "auth", "login", "--remote", "--no-wait",
		"--remote-callback-url", "https://perohub.peropero.net/auth/callback")
	if code != output.ExitValidation || !strings.Contains(stderr, "forbidden_web_callback") {
		t.Fatalf("expected forbidden_web_callback, got code=%d stderr=%s", code, stderr)
	}

	// 2. 启动远程静态回执页授权
	code, stdout, stderr := env.runCLI("", "auth", "login", "--remote", "--no-wait", "--qr=false")
	if code != output.ExitOK {
		t.Fatalf("start remote login failed: code=%d stderr=%s", code, stderr)
	}
	res := decodeMap(t, stdout)["data"].(map[string]any)
	authURL := res["authUrl"].(string)
	// 从授权 URL 提取 state（模拟飞书回调回传给独立静态页）
	idx := strings.Index(authURL, "state=")
	if idx < 0 {
		t.Fatalf("missing state in authURL: %s", authURL)
	}
	stateVal := strings.SplitN(authURL[idx+len("state="):], "&", 2)[0]

	// 3. 粘贴裸 JWT 时必须直接拒绝（禁止复用浏览器 Token）
	if _, _, err := auth.ParseRemoteReceipt(issuedJWT); err == nil {
		t.Fatalf("expected raw JWT receipt to be rejected")
	}

	// 4. 提交独立静态页生成的 phcode_ 回执完成独立会话登录
	payload, _ := json.Marshal(map[string]string{"code": "feishu_once_code", "state": stateVal})
	receipt := "phcode_" + base64.RawURLEncoding.EncodeToString(payload)
	code, stdout, stderr = env.runCLI(receipt, "auth", "login", "--complete-stdin")
	if code != output.ExitOK {
		t.Fatalf("complete remote login failed: code=%d stderr=%s", code, stderr)
	}
	comp := decodeMap(t, stdout)["data"].(map[string]any)
	if comp["userId"] != "305" || comp["sid"] != "sid-remote-1" {
		t.Fatalf("unexpected complete remote login result: %+v", comp)
	}
	// 确认日志/输出不含明文 JWT
	if strings.Contains(stdout, issuedJWT) {
		t.Fatalf("JWT leaked into stdout!")
	}

	// 5. 终端交互式 auth login 统一走静态回执页（不监听本地端口），自动拉起浏览器并从 stdin 接收回执完成登录
	env2 := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env2.httpClient = srv.Client()
	pr, pw := io.Pipe()
	var outBuf, errBuf bytes.Buffer
	interactiveCode := cli.ExecuteWithDeps(context.Background(), []string{
		"--profile", env2.profile.Name,
		"--config-dir", env2.configDir,
		"--credential-dir", env2.credDir,
		"auth", "login", "--qr=false",
	}, cli.Deps{
		Stdin:        pr,
		Stdout:       &outBuf,
		Stderr:       &errBuf,
		HTTPClient:   srv.Client(),
		DownloadHTTP: srv.Client(),
		OpenBrowser: func(openedURL string) error {
			go func() {
				defer pw.Close()
				sIdx := strings.Index(openedURL, "state=")
				if sIdx < 0 {
					return
				}
				st := strings.SplitN(openedURL[sIdx+len("state="):], "&", 2)[0]
				p, _ := json.Marshal(map[string]string{"code": "feishu_once_code", "state": st})
				_, _ = pw.Write([]byte("phcode_" + base64.RawURLEncoding.EncodeToString(p) + "\n"))
			}()
			return nil
		},
	})
	if interactiveCode != output.ExitOK {
		t.Fatalf("interactive static-receipt login failed: code=%d stderr=%s", interactiveCode, errBuf.String())
	}
	interData := decodeMap(t, outBuf.String())["data"].(map[string]any)
	if interData["mode"] != "receipt_interactive" || interData["userId"] != "305" {
		t.Fatalf("unexpected interactive login data: %+v", interData)
	}

	// 6. auth handoff-export 同样走静态回执页且绝不落本机盘
	env3 := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env3.httpClient = srv.Client()
	pr3, pw3 := io.Pipe()
	var outBuf3, errBuf3 bytes.Buffer
	handoffCode := cli.ExecuteWithDeps(context.Background(), []string{
		"--profile", env3.profile.Name,
		"--config-dir", env3.configDir,
		"--credential-dir", env3.credDir,
		"auth", "handoff-export", "--qr=false",
	}, cli.Deps{
		Stdin:        pr3,
		Stdout:       &outBuf3,
		Stderr:       &errBuf3,
		HTTPClient:   srv.Client(),
		DownloadHTTP: srv.Client(),
		OpenBrowser: func(openedURL string) error {
			go func() {
				defer pw3.Close()
				sIdx := strings.Index(openedURL, "state=")
				if sIdx < 0 {
					return
				}
				st := strings.SplitN(openedURL[sIdx+len("state="):], "&", 2)[0]
				p, _ := json.Marshal(map[string]string{"code": "feishu_once_code", "state": st})
				_, _ = pw3.Write([]byte("phcode_" + base64.RawURLEncoding.EncodeToString(p) + "\n"))
			}()
			return nil
		},
	})
	if handoffCode != output.ExitOK {
		t.Fatalf("handoff-export failed: code=%d stderr=%s", handoffCode, errBuf3.String())
	}
	var envHandoff auth.HandoffEnvelope
	if err := json.Unmarshal([]byte(outBuf3.String()), &envHandoff); err != nil || envHandoff.Token != issuedJWT {
		t.Fatalf("unexpected handoff envelope: err=%v out=%s", err, outBuf3.String())
	}
	// 确认 handoff-export 未将凭据落在本机目录
	if saved, _ := auth.NewCredentialStore(env3.credDir).ListForSource(auth.SourceFromProfile(env3.profile)); len(saved) != 0 {
		t.Fatalf("handoff-export must not save credentials locally, found %d", len(saved))
	}
}

func TestAuthIdentitySourceBindingMismatch(t *testing.T) {
	now := time.Now().Unix()
	env := setupTestEnv(t, "https://test-perohub.peropero.net", "https://api.admin.dev.peropero.net/user",
		"https://api.admin.dev.peropero.net/services/perohub/api", "https://api.admin.dev.peropero.net/services/perohub/api")
	env.seedCredential("281", "281", "张三", "sid-1", "jti-1", now, now+14400)

	// 切换 peroUserUrl 后，原身份源的凭据必须不可读取（绝不跨身份实例复用）
	otherProfile := env.profile
	otherProfile.PeroUserURL = "https://api.admin.peropero.net/user"
	store := auth.NewCredentialStore(env.credDir)
	if _, err := store.Resolve(auth.SourceFromProfile(otherProfile), "281"); err == nil {
		t.Fatalf("expected credential bound to different peroUserUrl to be rejected")
	}

	// 校验 config.ValidateServiceURL 拒绝明文公网 HTTP
	if err := config.ValidateServiceURL("http://perohub.peropero.net", false); err == nil {
		t.Fatalf("expected non-loopback HTTP URL to be rejected")
	}

	// 校验默认 prod/test 配置均使用 Perohub 同一飞书应用、独立 /cli-auth/callback 回执页且生产与测试身份/旧服务已分离
	defCfg := config.DefaultConfig()
	if defCfg.Profiles["prod"].FeishuAppID != config.DefaultFeishuAppID ||
		defCfg.Profiles["prod"].PeroUserURL != "https://api.admin.peropero.net/user" ||
		defCfg.Profiles["prod"].ServiceBases[string(config.TargetLegacyCreateHub)] != "https://api.admin.peropero.net/services/perohub/api" ||
		defCfg.Profiles["prod"].ServiceBases[string(config.TargetLegacyTask)] != "https://api.admin.peropero.net/services/perohub/api" ||
		defCfg.Profiles["prod"].RemoteCallbackURL != "https://perohub.peropero.net/cli-auth/callback" ||
		defCfg.Profiles["test"].PeroUserURL != "https://api.admin.dev.peropero.net/user" ||
		defCfg.Profiles["test"].RemoteCallbackURL != "https://test-perohub.peropero.net/cli-auth/callback" {
		t.Fatalf("unexpected default Feishu app / identity / remote callback config: %+v", defCfg.Profiles)
	}
	if warns := defCfg.ColocationWarnings("prod", config.TargetLegacyTask); len(warns) != 0 {
		t.Fatalf("expected zero colocation warnings for prod legacy-task after cutover, got %+v", warns)
	}
	if warns := defCfg.ColocationWarnings("prod", config.TargetLegacyCreateHub); len(warns) != 0 {
		t.Fatalf("expected zero colocation warnings for prod legacy-createhub, got %+v", warns)
	}
}
