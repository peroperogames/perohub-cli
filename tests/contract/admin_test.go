package contract_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/output"
)

func TestAdminGrantClosedLoopProdBlockDriftAndUnknownOutcome(t *testing.T) {
	var (
		goldQty       atomic.Int64
		posID         atomic.Value
		depositMode   atomic.Value // "ok" | "already_applied" | "in_progress"
		lastCommandID atomic.Value
		depositCalls  atomic.Int32
	)
	goldQty.Store(50)
	posID.Store("pos-test-app-1")
	depositMode.Store("ok")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/modules/admin/projects/1001/project/environments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"environments": []any{
					map[string]any{"id": "env-test", "label": "测试服", "posId": posID.Load().(string), "production": false},
					map[string]any{"id": "env-prod", "label": "正式服", "posId": "pos-prod-app-9", "production": true},
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/players/player-1/inventory"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []any{
					map[string]any{"itemId": "inv-1", "slug": "gold_coin", "name": "金币", "type": "currency", "quantity": goldQty.Load()},
				},
				"start": 0,
				"total": 1,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/players/player-1/inventory/deposit"):
			depositCalls.Add(1)
			lastCommandID.Store(r.Header.Get("Idempotency-Key"))
			switch depositMode.Load().(string) {
			case "ok":
				goldQty.Add(100)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []any{
						map[string]any{"itemId": "inv-1", "slug": "gold_coin", "name": "金币", "type": "currency", "quantity": goldQty.Load()},
					},
				})
			case "already_applied":
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":   "pos_command_already_applied",
					"message": "command already succeeded on POS",
				})
			case "in_progress":
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":   "pos_command_in_progress",
					"message": "command still running on POS",
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "运营甲", "sid-1", "jti-1", now, now+14400)

	// 1. 生产环境发道具必须硬拒绝（即使 --dry-run 阶段也直接 exit 4）
	code, _, stderr := env.runCLI("", "admin", "+grant",
		"--project", "1001", "--env", "正式服",
		"--player-id", "player-1", "--item", "gold_coin", "--quantity", "100",
		"--reason", "误选正式服", "--dry-run")
	if code != output.ExitPermission || !strings.Contains(stderr, "test_environment_only") {
		t.Fatalf("expected test_environment_only on prod env, got code=%d stderr=%s", code, stderr)
	}

	// 2. 测试服预览（exit 10 + confirmToken + 发前背包快照）
	code, _, stderr = env.runCLI("", "admin", "+grant",
		"--project", "1001", "--env", "测试服",
		"--player-id", "player-1", "--item", "gold_coin", "--quantity", "100",
		"--reason", "验收奖励配置", "--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 confirmation gate, got code=%d stderr=%s", code, stderr)
	}
	errObj := decodeMap(t, stderr)["error"].(map[string]any)
	driftToken := errObj["confirmToken"].(string)
	if driftToken == "" {
		t.Fatalf("missing confirmToken in preview output")
	}

	// 3. 模拟预览后、确认前绑定 posId 发生并发漂移 -> 必须立即作废并拒绝执行！
	posID.Store("pos-test-app-CHANGED")
	code, _, stderr = env.runCLI("", "admin", "+grant", "--confirm", driftToken)
	if code != output.ExitError || !strings.Contains(stderr, "confirm_target_drifted") {
		t.Fatalf("expected confirm_target_drifted when posId changed, got code=%d stderr=%s", code, stderr)
	}
	if depositCalls.Load() != 0 {
		t.Fatalf("deposit must NOT have been called after binding drift!")
	}

	// 4. 恢复正常闭环：预览 -> 显式确认 -> 使用锁定 commandId 发放 -> 自动读回背包核对（50 -> 150）
	code, _, stderr = env.runCLI("", "admin", "+grant",
		"--project", "1001", "--env", "测试服",
		"--player-id", "player-1", "--item", "gold_coin", "--quantity", "100",
		"--reason", "验收奖励配置", "--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10, got %d", code)
	}
	previewErr := decodeMap(t, stderr)["error"].(map[string]any)
	goodToken := previewErr["confirmToken"].(string)
	previewCmdID := previewErr["commandId"].(string)

	code, stdout, stderr := env.runCLI("", "admin", "+grant", "--confirm", goodToken)
	if code != output.ExitOK {
		t.Fatalf("grant confirm failed: code=%d stderr=%s", code, stderr)
	}
	if gotCmdID := lastCommandID.Load().(string); gotCmdID != previewCmdID {
		t.Fatalf("Idempotency-Key mismatch! preview=%s sent=%s", previewCmdID, gotCmdID)
	}
	grantData := decodeMap(t, stdout)["data"].(map[string]any)
	verif := grantData["verification"].([]any)[0].(map[string]any)
	if int64(verif["verifiedQuantityAfter"].(float64)) != 150 {
		t.Fatalf("expected verifiedQuantityAfter=150 after readback, got %+v", verif)
	}

	// 5. 同一 confirmToken 严禁重放
	code, _, stderr = env.runCLI("", "admin", "+grant", "--confirm", goodToken)
	if code == output.ExitOK || !strings.Contains(stderr, "confirm_token_replayed") {
		t.Fatalf("expected confirm_token_replayed, got code=%d stderr=%s", code, stderr)
	}

	// 6. pos_command_already_applied 映射为成功 + warning
	depositMode.Store("already_applied")
	code, _, stderr = env.runCLI("", "admin", "+grant",
		"--project", "1001", "--env", "测试服",
		"--player-id", "player-1", "--item", "gold_coin", "--quantity", "10",
		"--reason", "幂等测试", "--dry-run")
	tokApplied := decodeMap(t, stderr)["error"].(map[string]any)["confirmToken"].(string)
	code, stdout, stderr = env.runCLI("", "admin", "+grant", "--confirm", tokApplied)
	if code != output.ExitOK || !strings.Contains(stdout, "pos_command_already_applied") {
		t.Fatalf("expected pos_command_already_applied mapped to ok + warning, got code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	// 7. pos_command_in_progress 映射为 outcome=unknown 并保留原 commandId（绝不自动换新 UUID 重试）
	depositMode.Store("in_progress")
	code, _, stderr = env.runCLI("", "admin", "+grant",
		"--project", "1001", "--env", "测试服",
		"--player-id", "player-1", "--item", "gold_coin", "--quantity", "10",
		"--reason", "未知态测试", "--dry-run")
	inProgPreview := decodeMap(t, stderr)["error"].(map[string]any)
	tokUnknown := inProgPreview["confirmToken"].(string)
	expectedCmdID := inProgPreview["commandId"].(string)
	callsBefore := depositCalls.Load()

	code, _, stderr = env.runCLI("", "admin", "+grant", "--confirm", tokUnknown)
	if code == output.ExitOK {
		t.Fatalf("expected non-zero exit on pos_command_in_progress")
	}
	unkErr := decodeMap(t, stderr)["error"].(map[string]any)
	if unkErr["outcome"] != "unknown" || unkErr["commandId"] != expectedCmdID {
		t.Fatalf("expected outcome=unknown and preserved commandId=%s, got %+v", expectedCmdID, unkErr)
	}
	if depositCalls.Load() != callsBefore+1 {
		t.Fatalf("must NOT auto-retry on unknown outcome!")
	}
}
