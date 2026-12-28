package contract_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/output"
)

func TestPhase3CreateDirectoryWritesConfirmGateAndNoIdempotencyKey(t *testing.T) {
	var sawIdempotencyHeader atomic.Bool
	var mkdirCalls atomic.Int32
	var trashCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != "" {
			sawIdempotencyHeader.Store(true)
		}
		switch r.URL.Path {
		case "/v1/create/directory/create":
			mkdirCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"dir_id": 9901}})
		case "/v1/create/recycle_bin/set_file":
			trashCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"ok": true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "美术甲", "sid-1", "jti-1", now, now+14400)

	// 1. +mkdir 未传 --confirm 必须返回 exit 10 + confirmToken，且不调用远端写接口
	code, _, stderr := env.runCLI("", "assets", "+mkdir", "--parent-id", "8801", "--name", "角色立绘")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 for assets +mkdir without confirm, got code=%d stderr=%s", code, stderr)
	}
	if mkdirCalls.Load() != 0 {
		t.Fatalf("mkdir must not be called before confirmation")
	}
	tok := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)

	// 2. 携带 confirmToken 确认执行；验证 CreateHub 写请求绝不发送 Idempotency-Key！
	code, stdout, stderr := env.runCLI("", "assets", "+mkdir", "--confirm", tok)
	if code != output.ExitOK {
		t.Fatalf("confirmed mkdir failed: code=%d stderr=%s", code, stderr)
	}
	if mkdirCalls.Load() != 1 {
		t.Fatalf("expected 1 mkdir call, got %d", mkdirCalls.Load())
	}
	if sawIdempotencyHeader.Load() {
		t.Fatalf("CreateHub writes must NOT send Idempotency-Key header!")
	}
	if !strings.Contains(stdout, "9901") {
		t.Fatalf("expected dir_id 9901 in stdout, got %s", stdout)
	}

	// 3. +trash 同样强制两阶段确认，且不同操作 confirmToken 不能混用
	code, _, stderr = env.runCLI("", "assets", "+trash", "--id", "12345", "--type", "file", "--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 for assets +trash, got code=%d stderr=%s", code, stderr)
	}
	trashTok := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)

	// 用 trash 的 confirmToken 尝试执行 mkdir 必须被拒绝
	code, _, stderr = env.runCLI("", "assets", "+mkdir", "--confirm", trashTok)
	if code != output.ExitValidation || !strings.Contains(stderr, "confirm_operation_mismatch") {
		t.Fatalf("expected confirm_operation_mismatch, got code=%d stderr=%s", code, stderr)
	}
	// 正确用于 +trash 执行成功
	code, _, stderr = env.runCLI("", "assets", "+trash", "--confirm", trashTok)
	if code != output.ExitOK || trashCalls.Load() != 1 {
		t.Fatalf("confirmed trash failed: code=%d calls=%d stderr=%s", code, trashCalls.Load(), stderr)
	}
}

func TestPhase3DataPartnerMusicOrgAndHostLarkMeta(t *testing.T) {
	var dataAskSawUUID atomic.Bool
	var cdnSawAuth atomic.Bool

	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			cdnSawAuth.Store(true)
		}
		_, _ = w.Write([]byte("AUDIO_BYTES:" + r.URL.Path))
	}))
	defer cdnSrv.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/lark/document/meta":
			_ = json.NewEncoder(w).Encode(map[string]any{"title": "活动策划案", "obj_type": "docx"})
		case r.URL.Path == "/api/v1/modules/data/projects/1001/project-panels":
			_ = json.NewEncoder(w).Encode(map[string]any{"panels": []any{map[string]any{"id": "p1", "title": "核心大盘"}}})
		case r.URL.Path == "/api/v1/modules/data/projects/1001/datasets":
			_ = json.NewEncoder(w).Encode(map[string]any{"datasets": []any{map[string]any{"key": "dau"}}})
		case r.URL.Path == "/api/v1/modules/data/projects/1001/alerts/summary":
			_ = json.NewEncoder(w).Encode(map[string]any{"open": 0})
		case r.URL.Path == "/api/v1/modules/data/projects/1001/jobs/overview":
			_ = json.NewEncoder(w).Encode(map[string]any{"workers": map[string]any{"alive": 2}})
		case r.URL.Path == "/api/v1/modules/data/projects/1001/ask" && r.Method == http.MethodPost:
			if len(r.Header.Get("Idempotency-Key")) == 36 {
				dataAskSawUUID.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"outcome": "answer", "today": "2026-12-28"})
		case r.URL.Path == "/v1/partner/partners":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"partners": []any{map[string]any{"id": "51", "name": "画师A"}}}})
		case r.URL.Path == "/v1/partner/lists":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"lists": []any{map[string]any{"id": "1", "title": "候选画师"}}}})
		case r.URL.Path == "/v1/music/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"musics": []any{map[string]any{"id": "5001", "title": "Cyber Beat"}}}})
		case r.URL.Path == "/v1/music/info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"music": map[string]any{
						"id":         "5001",
						"title":      "Cyber Beat",
						"source_url": cdnSrv.URL + "/cyber_beat.wav?sign=MUSICSECRET",
						"cover_url":  cdnSrv.URL + "/cyber_beat.png",
					},
				},
			})
		case r.URL.Path == "/api/v1/modules/hr/directory":
			_ = json.NewEncoder(w).Encode(map[string]any{"employees": []any{map[string]any{"name": "张三"}}})
		case r.URL.Path == "/api/v1/modules/finance/budgets":
			_ = json.NewEncoder(w).Encode(map[string]any{"budgets": []any{map[string]any{"id": "b-1"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env2 := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env2.httpClient = srv.Client()

	now := nowUnix()
	env2.seedCredential("281", "281", "策划甲", "sid-1", "jti-1", now, now+14400)

	checks := [][]string{
		{"host", "+lark-meta", "--url", "https://example.feishu.cn/docx/abc"},
		{"data", "+panels", "--project", "1001"},
		{"data", "+datasets", "--project", "1001"},
		{"data", "+alerts", "--project", "1001"},
		{"data", "+jobs", "--project", "1001"},
		{"data", "+ask", "--project", "1001", "--question", "过去 7 天留存变化？"},
		{"partner", "+list", "--q", "画师"},
		{"partner", "+lists"},
		{"music", "+list", "--all"},
		{"hr", "+directory"},
		{"finance", "+budgets"},
	}
	for _, args := range checks {
		code, stdout, stderr := env2.runCLI("", args...)
		if code != output.ExitOK {
			t.Fatalf("command %v failed: code=%d stderr=%s", args, code, stderr)
		}
		if decodeMap(t, stdout)["ok"] != true {
			t.Fatalf("command %v returned ok!=true: %s", args, stdout)
		}
	}
	if !dataAskSawUUID.Load() {
		t.Fatalf("expected data +ask to attach UUID Idempotency-Key")
	}

	// 验证 music +pull 走独立无 Bearer 下载且 manifest 零签名泄漏
	outDir := filepath.Join(t.TempDir(), "music-out")
	code, stdout, stderr := env2.runCLI("", "music", "+pull", "--id", "5001", "--kind", "all", "--out", outDir)
	if code != output.ExitOK {
		t.Fatalf("music +pull failed: code=%d stderr=%s", code, stderr)
	}
	if cdnSawAuth.Load() {
		t.Fatalf("music +pull MUST NOT send Authorization header to CDN!")
	}
	manifestRaw, err := os.ReadFile(filepath.Join(outDir, "manifest.json"))
	if err != nil {
		t.Fatalf("music manifest missing: %v", err)
	}
	if strings.Contains(string(manifestRaw), "MUSICSECRET") || strings.Contains(stdout, "MUSICSECRET") {
		t.Fatalf("music signed URL leaked into manifest or stdout!")
	}
}
