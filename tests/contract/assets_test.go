package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/download"
	"github.com/peroperogames/perohub-cli/internal/output"
)

func TestAssetsPullAuditIncrementalAnomalyAndNoLeak(t *testing.T) {
	var auditCount atomic.Int32
	var downloadCalls atomic.Int32
	var cdnSawAuth atomic.Bool

	// 独立 CDN 模拟服务器（验证零 Bearer 发送与带签名参数 URL 脱敏）
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloadCalls.Add(1)
		if r.Header.Get("Authorization") != "" {
			cdnSawAuth.Store(true)
		}
		_, _ = w.Write([]byte("FILE_CONTENT:" + r.URL.Path))
	}))
	defer cdnSrv.Close()

	// CreateHub 模拟服务器
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/create/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"page":       1,
					"total_size": 3,
					"creates": []any{
						map[string]any{"id": 101, "root": 1001, "dir_id": 8801, "title": "hero_a"},
						// 快捷方式指向 102
						map[string]any{"id": 999, "root": 1001, "dir_id": 8801, "title": "shortcut_b", "is_shortcut": true, "target_file_id": 102},
						map[string]any{"id": 103, "root": 1001, "dir_id": 8801, "title": "hero_c"},
					},
				},
			})
		case "/v1/create/one":
			id := r.URL.Query().Get("id")
			titleMap := map[string]string{"101": "hero_a", "102": "hero_b", "103": "hero_c"}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"create": map[string]any{
						"id": id, "root": 1001, "dir_id": 8801, "title": titleMap[id],
						"metadata": map[string]any{
							"file_id": id, "dir_id": 8801, "file_ext": "psd",
							"dir_info": map[string]any{"id": 8801, "root": 1001, "name": "characters"},
						},
						"files": []any{
							map[string]any{
								"aw_id":      id,
								"version_ts": 1735000001,
								"ext":        "psd",
								"url":        cdnSrv.URL + "/" + id + ".psd?q-sign-algorithm=sha1&q-signature=SUPERSECRET999",
								"sample_url": cdnSrv.URL + "/" + id + "_preview.png?token=PREVIEWSECRET",
							},
						},
					},
				},
			})
		case "/v1/create/history_file":
			id := r.URL.Query().Get("id")
			if id == "" {
				id = r.URL.Query().Get("file_id")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"file_id":    id,
					"version_ts": 1734000000,
					"files": []any{
						map[string]any{
							"aw_id":      id,
							"version_ts": 1734000000,
							"ext":        "psd",
							"url":        cdnSrv.URL + "/" + id + "_old.psd?q-signature=OLDSECRET",
						},
					},
				},
			})
		case "/v1/create/notify/send_file_download_and_export":
			n := auditCount.Add(1)
			// 第 2 次下载上报触发 100710 异常下载预警 -> 必须立即中止第 3 个文件！
			if n == 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 100710,
					"msg":  "下载数量超出预警范围，已上报异常操作",
					"data": map[string]any{"ok": true},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"ok": true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	env := setupTestEnv(t, apiSrv.URL, apiSrv.URL, apiSrv.URL, apiSrv.URL)
	env.httpClient = apiSrv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "美术A", "sid-1", "jti-1", now, now+14400)

	outDir := filepath.Join(t.TempDir(), "art-out")

	// 1. 首次拉取 3 个文件：第 2 个触发 100710，第 3 个必须被熔断中止
	code, stdout, stderr := env.runCLI("", "assets", "+pull", "--project", "1001", "--dir-id", "8801", "--out", outDir)
	if code != output.ExitOK {
		t.Fatalf("pull failed: code=%d stderr=%s", code, stderr)
	}
	if cdnSawAuth.Load() {
		t.Fatalf("SECURITY VIOLATION: CDN download request carried Authorization header!")
	}
	respEnv := decodeMap(t, stdout)
	data := respEnv["data"].(map[string]any)
	if int(data["downloaded"].(float64)) != 2 || int(data["aborted"].(float64)) != 1 || data["anomalyTripped"] != true {
		t.Fatalf("expected downloaded=2 aborted=1 anomalyTripped=true, got %+v", data)
	}
	if downloadCalls.Load() != 2 || auditCount.Load() != 2 {
		t.Fatalf("expected 2 downloads and 2 audits before 100710 stop, got dl=%d audit=%d", downloadCalls.Load(), auditCount.Load())
	}
	// 确认签名 URL 绝不泄漏到 stdout 或 manifest.json
	manifestBytes, err := os.ReadFile(filepath.Join(outDir, download.ManifestFileName))
	if err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	if strings.Contains(string(manifestBytes), "SUPERSECRET999") || strings.Contains(stdout, "SUPERSECRET999") {
		t.Fatalf("signed URL leaked into manifest or stdout!")
	}

	// 2. 第二次拉取已下载的 101：必须增量跳过，且不新增下载与审计次数！
	prevDL, prevAudit := downloadCalls.Load(), auditCount.Load()
	code, stdout, stderr = env.runCLI("", "assets", "+pull", "--id", "101", "--out", outDir)
	if code != output.ExitOK {
		t.Fatalf("incremental pull failed: code=%d stderr=%s", code, stderr)
	}
	data2 := decodeMap(t, stdout)["data"].(map[string]any)
	if int(data2["skipped"].(float64)) != 1 || int(data2["downloaded"].(float64)) != 0 {
		t.Fatalf("expected skipped=1 downloaded=0, got %+v", data2)
	}
	if downloadCalls.Load() != prevDL || auditCount.Load() != prevAudit {
		t.Fatalf("incremental skip must NOT download or report audit!")
	}

	// 3. 本地修改已下载文件：默认必须拒绝覆盖（local_file_modified）
	localFile := filepath.Join(outDir, "characters", "hero_a.psd")
	if err := os.WriteFile(localFile, []byte("LOCAL_ARTIST_EDIT"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = env.runCLI("", "assets", "+pull", "--id", "101", "--out", outDir)
	if code == output.ExitOK || !strings.Contains(stderr, "local_file_modified") {
		t.Fatalf("expected local_file_modified refusal, got code=%d stderr=%s", code, stderr)
	}

	// 4. 拉取历史版本（--version 1734000000）与预览图（--variant preview）到独立目录
	histOut := filepath.Join(t.TempDir(), "hist")
	code, stdout, stderr = env.runCLI("", "assets", "+pull", "--id", "101", "--version", "1734000000", "--out", histOut)
	if code != output.ExitOK {
		t.Fatalf("historical pull failed: code=%d stderr=%s", code, stderr)
	}
	histBytes, err := os.ReadFile(filepath.Join(histOut, "characters", "hero_a.psd"))
	if err != nil || !strings.Contains(string(histBytes), "/101_old.psd") {
		t.Fatalf("expected historical version content, got %q err=%v", string(histBytes), err)
	}

	prevOut := filepath.Join(t.TempDir(), "preview")
	code, _, stderr = env.runCLI("", "assets", "+pull", "--id", "101", "--variant", "preview", "--out", prevOut)
	if code != output.ExitOK {
		t.Fatalf("preview pull failed: code=%d stderr=%s", code, stderr)
	}
	prevBytes, err := os.ReadFile(filepath.Join(prevOut, "characters", "hero_a.psd"))
	if err != nil || !strings.Contains(string(prevBytes), "/101_preview.png") {
		t.Fatalf("expected preview sample_url content, got %q err=%v", string(prevBytes), err)
	}
}

func TestAssetsFilenameCollisionBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/create/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"page": 1, "total_size": 2,
					"creates": []any{
						map[string]any{"id": 201, "root": 1001, "dir_id": 8801, "title": "same_name"},
						map[string]any{"id": 202, "root": 1001, "dir_id": 8801, "title": "same_name"},
					},
				},
			})
		case "/v1/create/one":
			id := r.URL.Query().Get("id")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"create": map[string]any{
						"id": id, "root": 1001, "dir_id": 8801, "title": "same_name",
						"metadata": map[string]any{"file_id": id, "dir_id": 8801, "file_ext": "png"},
						"files":    []any{map[string]any{"aw_id": id, "version_ts": 1, "ext": "png", "url": "http://127.0.0.1:9/" + id + ".png"}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "美术A", "sid-1", "jti-1", now, now+14400)

	code, _, stderr := env.runCLI("", "assets", "+pull", "--project", "1001", "--dir-id", "8801", "--out", t.TempDir())
	if code == output.ExitOK || !strings.Contains(stderr, "filename_collision") {
		t.Fatalf("expected filename_collision refusal, got code=%d stderr=%s", code, stderr)
	}
}

func TestAssetsLiveCreateHubQuirksZeroRootShortcutAndRealFilename(t *testing.T) {
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ZIP_SPINE_BYTES"))
	}))
	defer cdnSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/create/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"page": 1, "total_size": 1,
					"creates": []any{
						map[string]any{
							"id": "9174", "is_short_cut": true, "title": "grapefruit",
							"metadata": map[string]any{
								"dir_info": map[string]any{"id": 208, "root": 0, "name": "得利"},
							},
						},
					},
				},
			})
		case "/v1/create/one":
			id := r.URL.Query().Get("id")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"create": map[string]any{
						"id": id, "is_short_cut": id == "9174", "title": "grapefruit",
						"metadata": map[string]any{
							"dir_info": map[string]any{"id": 208, "root": 0, "name": "得利"},
						},
						"files": []any{
							map[string]any{
								"aw_id": "9173", "version_ts": 1775203336,
								"name": "grapefruit.zip", "ext": "spine",
								"url": cdnSrv.URL + "/grapefruit.zip",
							},
						},
					},
				},
			})
		case "/v1/create/notify/send_file_download_and_export":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"ok": true}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	env := setupTestEnv(t, apiSrv.URL, apiSrv.URL, apiSrv.URL, apiSrv.URL)
	env.httpClient = apiSrv.Client()
	now := nowUnix()
	env.seedCredential("142", "142", "nekocon", "sid-1", "jti-1", now, now+14400)

	// 1. dir_info.root=0 不得误报 project_ownership_mismatch
	code, _, stderr := env.runCLI("", "assets", "+list", "--project", "203", "--recursive")
	if code != output.ExitOK {
		t.Fatalf("expected dir_info.root=0 to be accepted, got code=%d stderr=%s", code, stderr)
	}

	// 2. is_short_cut=true 自动解析真实作品 9173，并保留真实原件名 grapefruit.zip（而非 grapefruit.spine）
	outDir := t.TempDir()
	code, _, stderr = env.runCLI("", "assets", "+pull", "--id", "9174", "--out", outDir)
	if code != output.ExitOK {
		t.Fatalf("shortcut pull failed: code=%d stderr=%s", code, stderr)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "得利", "grapefruit.zip"))
	if err != nil || string(got) != "ZIP_SPINE_BYTES" {
		t.Fatalf("expected real filename grapefruit.zip, got %q err=%v", string(got), err)
	}
}

func TestDownloadPathSecurityAndInterruptedCleanup(t *testing.T) {
	outRoot := t.TempDir()
	outsideDir := t.TempDir()

	// 1. 路径穿越拒绝
	if _, _, err := download.SafeJoinInsideRoot(outRoot, "../escape.psd"); err == nil {
		t.Fatalf("expected path traversal ../escape.psd to be blocked")
	}
	if _, _, err := download.SafeJoinInsideRoot(outRoot, "/etc/passwd"); err == nil {
		t.Fatalf("expected absolute path to be blocked")
	}

	// 2. 符号链接逃逸拒绝
	symPath := filepath.Join(outRoot, "link_out")
	if err := os.Symlink(outsideDir, symPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := download.SafeJoinInsideRoot(outRoot, "link_out/evil.psd"); err == nil {
		t.Fatalf("expected symlink escape to be blocked")
	}

	// 3. 不可信下载域名拒绝
	dl := download.New(nil, []string{"peropero.net"}, false)
	if _, err := dl.ValidateDownloadURL("https://evil.example.com/a.psd"); err == nil {
		t.Fatalf("expected untrusted download host to be rejected")
	}

	// 4. 下载中断（Content-Length 截断）自动清理临时文件且不损坏目标路径
	truncSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial-only"))
	}))
	defer truncSrv.Close()

	dlLocal := download.New(truncSrv.Client(), []string{"127.0.0.1"}, true)
	manifest := &download.Manifest{Entries: map[string]download.ManifestEntry{}}
	_, err := dlLocal.Fetch(context.Background(), outRoot, manifest, download.ItemSpec{
		FileID:       "77",
		VersionTs:    1,
		Variant:      "original",
		URL:          truncSrv.URL + "/broken.psd",
		RelativePath: "broken.psd",
	}, false, false)
	if err == nil {
		t.Fatalf("expected truncated download to fail")
	}
	if _, statErr := os.Stat(filepath.Join(outRoot, "broken.psd")); !os.IsNotExist(statErr) {
		t.Fatalf("broken download must NOT leave partial target file behind")
	}
	entries, _ := os.ReadDir(outRoot)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".perohub-dl-") {
			t.Fatalf("temporary download file was not cleaned up: %s", e.Name())
		}
	}
}
