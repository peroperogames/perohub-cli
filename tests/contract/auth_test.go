package contract_test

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

// TestAuthAutoRelayE2EEFlowAndFallback 验证端到端加密中转槽（P-256 ECDH + AES-256-GCM）的全自动免复制登录、--no-wait/--wait 两步模式、handoff-export 与密文防篡改。
func TestAuthAutoRelayE2EEFlowAndFallback(t *testing.T) {
	now := time.Now().Unix()
	issuedJWT := makeTestJWT("306", "策划同事", "sid-relay-1", "jti-relay-1", now, now+14400)

	type relaySlot struct {
		publicKey      string
		nonceHash      string
		pollSecretHash string
		submitted      bool
		ephPublicKey   string
		iv             string
		ciphertext     string
	}
	var (
		mu       sync.Mutex
		slots    = map[string]*relaySlot{}
		nextSlot = 0
	)
	shaHex := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-relay":
			var body struct {
				PublicKey      string `json:"publicKey"`
				NonceHash      string `json:"nonceHash"`
				PollSecretHash string `json:"pollSecretHash"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			nextSlot++
			rid := "RelaySlotId_1234567890abcd_" + string(rune('a'+nextSlot))
			slots[rid] = &relaySlot{
				publicKey:      body.PublicKey,
				nonceHash:      body.NonceHash,
				pollSecretHash: body.PollSecretHash,
			}
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"relayId": rid, "expiresIn": 300})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/auth/cli-relay/") && strings.HasSuffix(r.URL.Path, "/key"):
			rid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/auth/cli-relay/"), "/key")
			var body struct{ Nonce string `json:"nonce"` }
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sl := slots[rid]
			mu.Unlock()
			if sl == nil || sl.submitted || sl.nonceHash != shaHex(body.Nonce) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"publicKey": sl.publicKey})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/auth/cli-relay/") && strings.HasSuffix(r.URL.Path, "/submit"):
			rid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/auth/cli-relay/"), "/submit")
			var body struct {
				Nonce        string `json:"nonce"`
				EphPublicKey string `json:"ephPublicKey"`
				IV           string `json:"iv"`
				Ciphertext   string `json:"ciphertext"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			defer mu.Unlock()
			sl := slots[rid]
			if sl == nil || sl.nonceHash != shaHex(body.Nonce) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if sl.submitted {
				w.WriteHeader(http.StatusConflict)
				return
			}
			sl.submitted = true
			sl.ephPublicKey = body.EphPublicKey
			sl.iv = body.IV
			sl.ciphertext = body.Ciphertext
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/auth/cli-relay/") && strings.HasSuffix(r.URL.Path, "/poll"):
			rid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/auth/cli-relay/"), "/poll")
			var body struct{ PollSecret string `json:"pollSecret"` }
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sl := slots[rid]
			if sl == nil || sl.pollSecretHash != shaHex(body.PollSecret) {
				mu.Unlock()
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if !sl.submitted {
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
				return
			}
			resp := map[string]any{
				"status":       "ready",
				"ephPublicKey": sl.ephPublicKey,
				"iv":           sl.iv,
				"ciphertext":   sl.ciphertext,
			}
			delete(slots, rid)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(resp)
		case r.URL.Path == "/v1/oauth/lark/web" && r.URL.Query().Get("code") == "feishu_auto_code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"token": issuedJWT,
					"user":  map[string]any{"user_id": "306", "nick_name": "策划同事"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 模拟浏览器 /cli-auth/callback.js 使用 P-256 ECDH + SHA-256 + AES-256-GCM 加密提交
	simulateBrowserCallback := func(authURL, codeVal string) {
		sIdx := strings.Index(authURL, "state=")
		if sIdx < 0 {
			t.Errorf("missing state in authURL: %s", authURL)
			return
		}
		fullState := strings.SplitN(authURL[sIdx+len("state="):], "&", 2)[0]
		parts := strings.SplitN(fullState, ".", 3)
		if len(parts) != 3 || parts[0] != "r1" {
			t.Errorf("expected r1.<relayId>.<nonce>, got %s", fullState)
			return
		}
		rid, nonce := parts[1], parts[2]
		keyReqBody, _ := json.Marshal(map[string]string{"nonce": nonce})
		keyResp, err := srv.Client().Post(srv.URL+"/api/auth/cli-relay/"+rid+"/key", "application/json", bytes.NewReader(keyReqBody))
		if err != nil || keyResp.StatusCode != http.StatusOK {
			t.Errorf("relay key fetch failed: err=%v resp=%v", err, keyResp)
			return
		}
		var keyData struct{ PublicKey string `json:"publicKey"` }
		_ = json.NewDecoder(keyResp.Body).Decode(&keyData)
		keyResp.Body.Close()

		cliPubRaw, _ := base64.RawURLEncoding.DecodeString(keyData.PublicKey)
		cliPub, err := ecdh.P256().NewPublicKey(cliPubRaw)
		if err != nil {
			t.Errorf("parse cli pub: %v", err)
			return
		}
		ephPriv, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Errorf("gen eph key: %v", err)
			return
		}
		shared, err := ephPriv.ECDH(cliPub)
		if err != nil {
			t.Errorf("ecdh: %v", err)
			return
		}
		aesKey := auth.DeriveRelayAESKey(shared, rid)
		blk, _ := aes.NewCipher(aesKey)
		gcm, _ := cipher.NewGCM(blk)
		iv := make([]byte, 12)
		_, _ = io.ReadFull(rand.Reader, iv)
		plain, _ := json.Marshal(map[string]string{"code": codeVal, "state": fullState})
		ct := gcm.Seal(nil, iv, plain, []byte(rid))

		subBody, _ := json.Marshal(map[string]string{
			"nonce":        nonce,
			"ephPublicKey": base64.RawURLEncoding.EncodeToString(ephPriv.PublicKey().Bytes()),
			"iv":           base64.RawURLEncoding.EncodeToString(iv),
			"ciphertext":   base64.RawURLEncoding.EncodeToString(ct),
		})
		subResp, err := srv.Client().Post(srv.URL+"/api/auth/cli-relay/"+rid+"/submit", "application/json", bytes.NewReader(subBody))
		if err != nil || subResp.StatusCode != http.StatusNoContent {
			t.Errorf("relay submit failed: err=%v resp=%v", err, subResp)
			return
		}
		subResp.Body.Close()
	}

	// 1. 默认一键 auth login：无需任何 stdin 复制粘贴，浏览器回调加密提交后自动完成登录
	env1 := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env1.httpClient = srv.Client()
	var out1, err1 bytes.Buffer
	code1 := cli.ExecuteWithDeps(context.Background(), []string{
		"--profile", env1.profile.Name,
		"--config-dir", env1.configDir,
		"--credential-dir", env1.credDir,
		"auth", "login", "--qr=false", "--timeout", "10",
	}, cli.Deps{
		Stdin:        strings.NewReader(""),
		Stdout:       &out1,
		Stderr:       &err1,
		HTTPClient:   srv.Client(),
		DownloadHTTP: srv.Client(),
		OpenBrowser: func(openedURL string) error {
			go func() {
				time.Sleep(50 * time.Millisecond)
				simulateBrowserCallback(openedURL, "feishu_auto_code")
			}()
			return nil
		},
	})
	if code1 != output.ExitOK {
		t.Fatalf("auto relay login failed: code=%d stderr=%s", code1, err1.String())
	}
	d1 := decodeMap(t, out1.String())["data"].(map[string]any)
	if d1["mode"] != "relay_auto" || d1["userId"] != "306" || d1["sid"] != "sid-relay-1" {
		t.Fatalf("unexpected auto relay login data: %+v", d1)
	}
	if strings.Contains(out1.String(), issuedJWT) {
		t.Fatalf("JWT leaked into stdout!")
	}

	// 2. AI Agent 两步自动模式：--no-wait（relayEnabled=true）+ 浏览器回调 + --wait 自动完成
	env2 := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env2.httpClient = srv.Client()
	cStart, outStart, errStart := env2.runCLI("", "auth", "login", "--no-wait", "--qr=false")
	if cStart != output.ExitOK {
		t.Fatalf("--no-wait failed: code=%d stderr=%s", cStart, errStart)
	}
	startData := decodeMap(t, outStart)["data"].(map[string]any)
	if startData["relayEnabled"] != true {
		t.Fatalf("expected relayEnabled=true, got %+v", startData)
	}
	simulateBrowserCallback(startData["authUrl"].(string), "feishu_auto_code")
	cWait, outWait, errWait := env2.runCLI("", "auth", "login", "--wait", "--timeout", "10")
	if cWait != output.ExitOK {
		t.Fatalf("--wait failed: code=%d stderr=%s", cWait, errWait)
	}
	wData := decodeMap(t, outWait)["data"].(map[string]any)
	if wData["mode"] != "relay_auto" || wData["userId"] != "306" {
		t.Fatalf("unexpected --wait login result: %+v", wData)
	}

	// 3. 校验错误 relayId（AAD 不匹配）或篡改密文时解密必须报错
	privRaw, pubRaw, err := auth.GenerateRelayKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	cliPub, _ := ecdh.P256().NewPublicKey(pubRaw)
	ephPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	shared, _ := ephPriv.ECDH(cliPub)
	aesKey := auth.DeriveRelayAESKey(shared, "relay-A")
	blk, _ := aes.NewCipher(aesKey)
	gcm, _ := cipher.NewGCM(blk)
	iv := make([]byte, 12)
	_, _ = io.ReadFull(rand.Reader, iv)
	ct := gcm.Seal(nil, iv, []byte(`{"code":"c","state":"s"}`), []byte("relay-A"))
	if _, _, err := auth.DecryptRelayPayload(
		privRaw, "relay-B",
		base64.RawURLEncoding.EncodeToString(ephPriv.PublicKey().Bytes()),
		base64.RawURLEncoding.EncodeToString(iv),
		base64.RawURLEncoding.EncodeToString(ct),
	); err == nil {
		t.Fatalf("expected DecryptRelayPayload to fail on mismatched relayId/AAD")
	}

	// 4. 跨语言真加密互操作向量：由真实 Node.js WebCrypto（callback.js 同款 P-256 ECDH + SHA-256 + AES-256-GCM）生成，验证 Go 端字节级兼容解密
	webCryptoPriv, err := base64.RawURLEncoding.DecodeString("Vy4QkJgcgVQutBg4kYnPlJvDR2BrjJP-3N-6AyE56os")
	if err != nil {
		t.Fatal(err)
	}
	gotCode, gotState, err := auth.DecryptRelayPayload(
		webCryptoPriv,
		"WebCryptoInteropSlot_0123456789a",
		"BOh_mGLW9tclkgTYFreU_ClS0nrcuZBrGA-nNPeSlv3v0Kz2LzLe0XGq4g-xuRahp2vzRHM58xX1Bk30Mq4QoRU",
		"efOPsj1tl8t-T2MI",
		"PYO3V2X5-IcyH3J8Zw0slfxfjNIsVMbr1LkmFqcECYTOh9ZVcq-TYHQ6OSmlqJ3C713vyom_MUYM00HfpmRdN4DvDPZYQ2f9xuUzCnhkV85NOwivdCg4_4yws2fkKCgvP4Y3i_A0DBlPyk7qQjbdfVD88tbB1WgQ",
	)
	if err != nil {
		t.Fatalf("real WebCrypto -> Go decrypt failed: %v", err)
	}
	if gotCode != "feishu_real_webcrypto_code" || gotState != "r1.WebCryptoInteropSlot_0123456789a.nonce_webcrypto_test" {
		t.Fatalf("unexpected WebCrypto interop result: code=%q state=%q", gotCode, gotState)
	}

	// 5. 瞬时 503 自动重试成功，且生成的 state 紧凑（<= 64 字符）
	var transientCalls int
	retrySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-relay" {
			transientCalls++
			if transientCalls == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"relayId": "CompactRelayId_1234567", "expiresIn": 300})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer retrySrv.Close()

	envRetry := setupTestEnv(t, retrySrv.URL, retrySrv.URL, retrySrv.URL, retrySrv.URL)
	envRetry.httpClient = retrySrv.Client()
	cRetry, outRetry, errRetry := envRetry.runCLI("", "auth", "login", "--no-wait", "--qr=false")
	if cRetry != output.ExitOK {
		t.Fatalf("retry relay login --no-wait failed: code=%d stderr=%s", cRetry, errRetry)
	}
	retryData := decodeMap(t, outRetry)["data"].(map[string]any)
	if retryData["relayEnabled"] != true || transientCalls != 2 {
		t.Fatalf("expected relay retry to succeed on 2nd attempt, got calls=%d data=%+v", transientCalls, retryData)
	}
	if _, hasReason := retryData["relayFallbackReason"]; hasReason {
		t.Fatalf("expected no relayFallbackReason on success, got %+v", retryData)
	}
	retryURL := retryData["authUrl"].(string)
	sIdx := strings.Index(retryURL, "state=")
	if sIdx < 0 {
		t.Fatalf("missing state in retry authUrl: %s", retryURL)
	}
	compactState := strings.SplitN(retryURL[sIdx+len("state="):], "&", 2)[0]
	if !strings.HasPrefix(compactState, "r1.CompactRelayId_1234567.") || len(compactState) > 64 {
		t.Fatalf("expected compact r1 state <= 64 chars, got len=%d state=%q", len(compactState), compactState)
	}

	// 6. 中转端点不可用（404）时优雅降级并透出非敏感 relayFallbackReason，不重试非瞬时 4xx
	var notFoundCalls int
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/auth/cli-relay" {
			notFoundCalls++
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer fallbackSrv.Close()

	envFallback := setupTestEnv(t, fallbackSrv.URL, fallbackSrv.URL, fallbackSrv.URL, fallbackSrv.URL)
	envFallback.httpClient = fallbackSrv.Client()
	cFallback, outFallback, errFallback := envFallback.runCLI("", "auth", "login", "--no-wait", "--qr=false")
	if cFallback != output.ExitOK {
		t.Fatalf("fallback relay login --no-wait failed: code=%d stderr=%s", cFallback, errFallback)
	}
	fbData := decodeMap(t, outFallback)["data"].(map[string]any)
	if fbData["relayEnabled"] != false || fbData["relayFallbackReason"] != "relay_create_http_404" || notFoundCalls != 1 {
		t.Fatalf("expected graceful fallback with relay_create_http_404 and 1 call, got calls=%d data=%+v", notFoundCalls, fbData)
	}
}
