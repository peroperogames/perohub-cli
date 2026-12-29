package contract_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/catalog"
	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

func TestCreateHubFull197RoutesCatalogCoverageAndRiskClassification(t *testing.T) {
	reg, err := catalog.DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	createCount := 0
	for _, op := range reg.List("assets") {
		if op.ServiceTarget == config.TargetLegacyCreateHub {
			createCount++
		}
	}
	if createCount != 197 {
		t.Fatalf("expected all 197 CreateHub routes registered in catalog, got %d", createCount)
	}

	// 校验关键风险定级不被自动生成破坏
	cosCb, err := reg.Get("create.convert_video.cos_callback")
	if err != nil || !cosCb.BlockedInV1 {
		t.Fatalf("expected COS webhook callback blockedInV1=true, got %+v err=%v", cosCb, err)
	}
	imgSearch, err := reg.Get("create.search_artwork_by_image")
	if err != nil || imgSearch.Kind != catalog.KindRead || imgSearch.RiskTier != catalog.RiskRead || imgSearch.ContentType != "multipart/form-data" {
		t.Fatalf("expected search_artwork_by_image as read multipart, got %+v err=%v", imgSearch, err)
	}
	for _, id := range []string{
		"create.recycle_bin.delete_file",
		"create.directory.delete",
		"create.layered.delete",
		"create.attachment.remove",
	} {
		permDelete, err := reg.Get(id)
		if err != nil || permDelete.Kind != catalog.KindWrite || permDelete.RiskTier != catalog.RiskIrreversibleWrite || !permDelete.BlockedInV1 {
			t.Fatalf("expected %s to be irreversible-write and hard-blocked (blockedInV1=true), got %+v err=%v", id, permDelete, err)
		}
	}
	// 可恢复的移入回收站与恢复仍保持开放
	for _, id := range []string{"create.recycle_bin.trash", "create.recycle_bin.restore_file"} {
		op, err := reg.Get(id)
		if err != nil || op.BlockedInV1 {
			t.Fatalf("expected recoverable recycle-bin op %s to remain enabled, got %+v err=%v", id, op, err)
		}
	}
}

func TestCreateHubMultipartSearchUploadFileHashDriftAndShortcuts(t *testing.T) {
	var sawMultipartImage atomic.Bool
	var sawUploadedBytes atomic.Value
	var sawUploadMD5 atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/create/directory":
			parent := r.URL.Query().Get("parent")
			if parent == "1001" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{"dirs": []any{map[string]any{"id": 8801, "parent": 1001, "name": "角色", "child_num": 1, "all_file_num": 5}}},
				})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{"dirs": []any{map[string]any{"id": 8802, "parent": 8801, "name": "立绘", "child_num": 0, "all_file_num": 5}}},
				})
			}
		case "/v1/create/search/file_keyword":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"files": []any{map[string]any{"id": 101}}}})
		case "/v1/create/search_artwork_by_image":
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				f, _, fErr := r.FormFile("image")
				if fErr == nil {
					b, _ := io.ReadAll(f)
					_ = f.Close()
					if string(b) == "PNG_REF_BYTES" {
						sawMultipartImage.Store(true)
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"results": []any{map[string]any{"id": 301}}}})
		case "/v1/create/tag/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"tags": []any{map[string]any{"id": 1, "name": "赛博"}}}})
		case "/v1/create/score_v2/get_version_detail":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"visual_score": 4.8, "content_score": 4.5}})
		case "/v1/create/recycle_bin/get_file":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"files": []any{map[string]any{"id": 9001}}}})
		case "/v1/create/recycle_bin/restore_file":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"ok": true}})
		case "/v1/create/multipart_upload/upload_single":
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				sawUploadMD5.Store(r.FormValue("md5"))
				f, _, fErr := r.FormFile("file")
				if fErr == nil {
					b, _ := io.ReadAll(f)
					_ = f.Close()
					sawUploadedBytes.Store(string(b))
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"url": "https://cdn.peropero.net/tmp/hero.psd"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "美术甲", "sid-1", "jti-1", now, now+14400)

	// 1. +tree 递归目录树
	code, stdout, stderr := env.runCLI("", "assets", "+tree", "--project", "1001", "--depth", "3")
	if code != output.ExitOK || !strings.Contains(stdout, "立绘") {
		t.Fatalf("assets +tree failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	// 2. +search 关键词与 --image 以图搜图（multipart 只读 POST，无需 exit 10）
	code, _, stderr = env.runCLI("", "assets", "+search", "--keyword", "主角")
	if code != output.ExitOK {
		t.Fatalf("assets +search keyword failed: code=%d stderr=%s", code, stderr)
	}
	refImg := filepath.Join(t.TempDir(), "ref.png")
	writeRawFile(t, refImg, []byte("PNG_REF_BYTES"))
	code, _, stderr = env.runCLI("", "assets", "+search", "--image", refImg)
	if code != output.ExitOK || !sawMultipartImage.Load() {
		t.Fatalf("assets +search --image failed: code=%d sawImg=%v stderr=%s", code, sawMultipartImage.Load(), stderr)
	}

	// 3. +tags / +scores / +recycle-bin
	for _, args := range [][]string{
		{"assets", "+tags", "--project", "1001"},
		{"assets", "+scores", "--id", "101"},
		{"assets", "+recycle-bin", "--project", "1001"},
	} {
		code, _, stderr = env.runCLI("", args...)
		if code != output.ExitOK {
			t.Fatalf("command %v failed: code=%d stderr=%s", args, code, stderr)
		}
	}

	// 4. +restore 强制 exit 10 -> --confirm
	code, _, stderr = env.runCLI("", "assets", "+restore", "--id", "9001", "--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 for assets +restore, got %d", code)
	}
	restoreTok := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)
	code, _, stderr = env.runCLI("", "assets", "+restore", "--confirm", restoreTok)
	if code != output.ExitOK {
		t.Fatalf("confirmed restore failed: code=%d stderr=%s", code, stderr)
	}

	// 5. +upload-single 绑定本地文件精确 SHA-256：若预览后文件被篡改，确认必须触发 confirm_target_drifted！
	uploadFile := filepath.Join(t.TempDir(), "hero.psd")
	writeRawFile(t, uploadFile, []byte("ORIGINAL_PSD_DATA"))
	code, _, stderr = env.runCLI("", "assets", "+upload-single", "--file", uploadFile, "--type", "1", "--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 for upload-single, got %d stderr=%s", code, stderr)
	}
	tamperedTok := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)
	// 篡改文件内容 -> 确认必须拒绝！
	if err := os.WriteFile(uploadFile, []byte("TAMPERED_PSD_DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = env.runCLI("", "assets", "+upload-single", "--confirm", tamperedTok)
	if code != output.ExitError || !strings.Contains(stderr, "confirm_target_drifted") {
		t.Fatalf("expected confirm_target_drifted when uploaded file changed after preview, got code=%d stderr=%s", code, stderr)
	}

	// 6. 未篡改场景重新预览并确认上传成功
	code, _, stderr = env.runCLI("", "assets", "+upload-single", "--file", uploadFile, "--type", "1", "--dry-run")
	goodUpTok := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)
	code, _, stderr = env.runCLI("", "assets", "+upload-single", "--confirm", goodUpTok)
	if code != output.ExitOK {
		t.Fatalf("confirmed upload-single failed: code=%d stderr=%s", code, stderr)
	}
	if sawUploadedBytes.Load() != "TAMPERED_PSD_DATA" || sawUploadMD5.Load() == "" {
		t.Fatalf("unexpected uploaded content=%v md5=%v", sawUploadedBytes.Load(), sawUploadMD5.Load())
	}

	// 7. 所有不可逆资源永久删除接口（即使通过 api 或 --dry-run）都必须被硬拒绝（exit 4 / blocked_in_v1），零上游请求
	for _, blockedID := range []string{
		"create.recycle_bin.delete_file",
		"create.directory.delete",
		"create.layered.delete",
		"create.attachment.remove",
	} {
		code, _, stderr = env.runCLI("", "api", blockedID, "--data", `{"id":9001}`, "--dry-run")
		if code != output.ExitPermission || !strings.Contains(stderr, "blocked_in_v1") {
			t.Fatalf("expected exit 4 blocked_in_v1 for permanent delete %s, got code=%d stderr=%s", blockedID, code, stderr)
		}
	}
	// 确认 COS webhook 回调被硬拒绝
	code, _, stderr = env.runCLI("", "api", "create.convert_video.cos_callback", "--data", `{}`)
	if code != output.ExitPermission || !strings.Contains(stderr, "blocked_in_v1") {
		t.Fatalf("expected blocked_in_v1 for COS webhook callback, got code=%d stderr=%s", code, stderr)
	}
}
