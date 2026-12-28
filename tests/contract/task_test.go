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

func TestTaskScopedVsCrossProjectAndContextFiltering(t *testing.T) {
	var sawUserTasksEndpoint atomic.Bool
	var lastQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/task/tasks/user/") {
			sawUserTasksEndpoint.Store(true)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v1/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "00000000-0000-0000-0000-000000000001", "userId": "281", "displayName": "策划甲",
			})
		case "/api/v1/directory/users/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"users":   []any{map[string]any{"userId": "302", "displayName": "李四"}},
				"hasMore": false,
			})
		case "/v1/task/access":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"user_id": "281", "scope_id": r.URL.Query().Get("scope_id"), "can_view": true},
			})
		case "/v1/task/tasks":
			lastQuery = r.URL.RawQuery
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"total":         1,
					"matched_count": 1,
					"tasks": []any{
						map[string]any{"id": "10", "scope_id": "1001", "task_no": "T-1", "title": "父任务占位", "status": "in-progress", "is_context": true},
						map[string]any{"id": "11", "scope_id": "1001", "task_no": "T-2", "title": "真实命中任务", "status": "todo", "is_context": false},
					},
				},
			})
		case "/v1/task/graph":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"nodes": []any{
						map[string]any{"id": "1", "task_no": "T-1", "title": "美术原画", "status": "in-progress"},
						map[string]any{"id": "2", "task_no": "T-2", "title": "动效制作", "status": "todo"},
						map[string]any{"id": "3", "task_no": "T-3", "title": "已完成节点", "status": "done"},
					},
					"dependency_edges": []any{
						map[string]any{"source": "1", "target": "2"},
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
	env.seedCredential("281", "281", "策划甲", "sid-1", "jti-1", now, now+14400)

	// 1. 项目内 --project 1001 --mine：绝不发 mine=true，必须发 scope_id=1001 & assignee_ids=281
	code, stdout, stderr := env.runCLI("", "task", "+list", "--project", "1001", "--mine", "--status", "todo,in-progress")
	if code != output.ExitOK {
		t.Fatalf("scoped mine task list failed: code=%d stderr=%s", code, stderr)
	}
	if strings.Contains(lastQuery, "mine=true") {
		t.Fatalf("BUG: scoped --project --mine must NOT send mine=true (server ignores scope_id)! query=%s", lastQuery)
	}
	if !strings.Contains(lastQuery, "scope_id=1001") || !strings.Contains(lastQuery, "assignee_ids=281") {
		t.Fatalf("expected scope_id=1001 and assignee_ids=281, got query=%s", lastQuery)
	}
	if !strings.Contains(lastQuery, "statuses=todo&statuses=in-progress") && !strings.Contains(lastQuery, "statuses=in-progress&statuses=todo") {
		t.Fatalf("expected repeated statuses query params, got %s", lastQuery)
	}

	// 验证 is_context=true 祖先节点被剥离，不计入 matchedCount
	data := decodeMap(t, stdout)["data"].(map[string]any)
	if int(data["matchedCount"].(float64)) != 1 || int(data["contextCount"].(float64)) != 1 {
		t.Fatalf("expected matchedCount=1 contextCount=1, got %+v", data)
	}
	tasks := data["tasks"].([]any)
	if len(tasks) != 1 || tasks[0].(map[string]any)["id"] != "11" {
		t.Fatalf("expected only non-context task 11 in tasks, got %+v", tasks)
	}

	// 2. 显式跨项目 --all-projects --mine：发送 mine=true 且不带 scope_id
	code, _, stderr = env.runCLI("", "task", "+list", "--all-projects", "--mine")
	if code != output.ExitOK {
		t.Fatalf("cross-project mine failed: code=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(lastQuery, "mine=true") || strings.Contains(lastQuery, "scope_id=") {
		t.Fatalf("expected mine=true without scope_id, got %s", lastQuery)
	}

	// 3. 查同事任务：通过通讯录解析 userId 并在项目范围内查询，绝不调用 /tasks/user/{id}
	code, _, stderr = env.runCLI("", "task", "+list", "--project", "1001", "--assignee", "李四")
	if code != output.ExitOK {
		t.Fatalf("assignee scoped query failed: code=%d stderr=%s", code, stderr)
	}
	if sawUserTasksEndpoint.Load() {
		t.Fatalf("SECURITY VIOLATION: called /tasks/user/{id} which skips scope visibility!")
	}
	if !strings.Contains(lastQuery, "assignee_ids=302") {
		t.Fatalf("expected resolved assignee_ids=302, got %s", lastQuery)
	}

	// 4. task +graph 自动识别前置阻塞卡点
	code, stdout, stderr = env.runCLI("", "task", "+graph", "--project", "1001")
	if code != output.ExitOK {
		t.Fatalf("task +graph failed: code=%d stderr=%s", code, stderr)
	}
	graphData := decodeMap(t, stdout)["data"].(map[string]any)
	if int(graphData["blockedCount"].(float64)) != 1 {
		t.Fatalf("expected blockedCount=1, got %+v", graphData)
	}
}

func TestLegacyHTTP200ErrorAndModuleServerRefused401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/me":
			// 底座仍认可当前令牌！
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "00000000-0000-0000-0000-000000000001", "userId": "281", "displayName": "张三",
			})
		case "/v1/task/tasks/100":
			// 旧服务返回 HTTP 200 但业务 code != 0
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 100803,
				"msg":  "任务已被修改，请刷新后重试",
				"data": map[string]any{"reason": "TASK_CONFLICT", "current_version": 9},
			})
		case "/v1/task/tasks/401":
			// 旧服务返回 401，但底座 /api/v1/me 返回 200 -> 应报 module_server_refused
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	env := setupTestEnv(t, srv.URL, srv.URL, srv.URL, srv.URL)
	env.httpClient = srv.Client()
	now := nowUnix()
	env.seedCredential("281", "281", "张三", "sid-1", "jti-1", now, now+14400)

	// 1. HTTP 200 + code != 0 绝不能返回 exit 0，且必须准确透出 TASK_CONFLICT
	code, _, stderr := env.runCLI("", "task", "+get", "--id", "100")
	if code == output.ExitOK {
		t.Fatalf("legacy HTTP 200 non-zero code MUST NOT return exit 0!")
	}
	errObj := decodeMap(t, stderr)["error"].(map[string]any)
	if errObj["type"] != "conflict" || errObj["upstreamReason"] != "TASK_CONFLICT" {
		t.Fatalf("expected conflict/TASK_CONFLICT, got %+v", errObj)
	}

	// 2. 旧服务 401 且底座仍认 -> module_server_refused，且不清除本地登录态
	code, _, stderr = env.runCLI("", "task", "+get", "--id", "401")
	if code != output.ExitPermission || !strings.Contains(stderr, "module_server_refused") {
		t.Fatalf("expected module_server_refused (exit 4), got code=%d stderr=%s", code, stderr)
	}
	// 确认本地凭据依然有效
	code, _, _ = env.runCLI("", "whoami")
	if code != output.ExitOK {
		t.Fatalf("module_server_refused must NOT wipe valid local session!")
	}
}
