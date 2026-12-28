package host

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// Me 获取当前成员在 Perohub 底座的完整资料与模块准入权限。
func Me(ctx context.Context, exec *executor.Executor, account string) (*executor.Result, map[string]any, error) {
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.me",
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var data map[string]any
	_ = json.Unmarshal(res.Data, &data)
	return res, data, nil
}

// Projects 列出指定模块下当前成员可进入的项目列表。
func Projects(ctx context.Context, exec *executor.Executor, moduleID, account string) (*executor.Result, []resolver.ProjectItem, error) {
	if strings.TrimSpace(moduleID) == "" {
		moduleID = "createhub"
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.projects.list",
		PathParams:  map[string]string{"moduleId": moduleID},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Projects []resolver.ProjectItem `json:"projects"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, err
	}
	return res, payload.Projects, nil
}

// SearchMembers 检索 Perohub 通讯录活跃成员并解析统一十进制 userId。
func SearchMembers(ctx context.Context, exec *executor.Executor, query, account string) (*executor.Result, []resolver.DirectoryUser, bool, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil, false, output.NewError(output.ExitValidation, "validation", "missing_query", "请通过 --query 提供搜索姓名或关键词", "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.directory.search",
		Body:        map[string]any{"query": q},
		Account:     account,
	})
	if err != nil {
		return nil, nil, false, err
	}
	var payload struct {
		Users   []resolver.DirectoryUser `json:"users"`
		HasMore bool                     `json:"hasMore"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, false, err
	}
	return res, payload.Users, payload.HasMore, nil
}

// ModulePermissions 查询当前用户在仓内模块（项目级或平台级）下的实时权限点。
func ModulePermissions(ctx context.Context, exec *executor.Executor, moduleID, projectInput, account string) (*executor.Result, map[string]any, error) {
	if strings.TrimSpace(moduleID) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_module", "请通过 --module 指定模块 ID（例如 admin、data）", "")
	}
	if strings.TrimSpace(projectInput) != "" {
		projectID, _, err := resolver.ResolveProjectID(ctx, exec, moduleID, projectInput, account)
		if err != nil {
			return nil, nil, err
		}
		res, err := exec.Invoke(ctx, executor.Request{
			OperationID: "host.module.permissions.project",
			PathParams:  map[string]string{"moduleId": moduleID, "projectId": projectID},
			Account:     account,
		})
		if err != nil {
			return nil, nil, err
		}
		var data map[string]any
		_ = json.Unmarshal(res.Data, &data)
		return res, data, nil
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.module.permissions.platform",
		PathParams:  map[string]string{"moduleId": moduleID},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var data map[string]any
	_ = json.Unmarshal(res.Data, &data)
	return res, data, nil
}

// LarkMeta 查询飞书文档链接的标题与对象类型（docx / wiki / bitable / webpage）。
func LarkMeta(ctx context.Context, exec *executor.Executor, rawURL, account string) (*executor.Result, map[string]any, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_url", "请通过 --url 指定飞书文档或网页链接", "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.lark.meta",
		QueryParams: map[string][]string{"url": {u}},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var data map[string]any
	_ = json.Unmarshal(res.Data, &data)
	return res, data, nil
}
