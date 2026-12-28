package data

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// Panels 查询数据中心项目共享面板或个人面板列表。
func Panels(ctx context.Context, exec *executor.Executor, projectInput, scope, account string) (*executor.Result, any, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "data", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	opID := "data.project_panels.list"
	if strings.EqualFold(strings.TrimSpace(scope), "personal") {
		opID = "data.panels.list"
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: opID,
		PathParams:  map[string]string{"projectId": projectID},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Datasets 列出项目数据集列表。
func Datasets(ctx context.Context, exec *executor.Executor, projectInput, account string) (*executor.Result, any, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "data", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "data.datasets.list",
		PathParams:  map[string]string{"projectId": projectID},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Alerts 查询项目告警概览或具体告警问题列表。
func Alerts(ctx context.Context, exec *executor.Executor, projectInput string, listIssues bool, state, severity string, limit int, account string) (*executor.Result, any, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "data", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	opID := "data.alerts.summary"
	query := map[string][]string{}
	if listIssues || state != "" || severity != "" {
		opID = "data.alerts.issues"
		if strings.TrimSpace(state) != "" {
			query["state"] = []string{strings.TrimSpace(state)}
		}
		if strings.TrimSpace(severity) != "" {
			query["severity"] = []string{strings.TrimSpace(severity)}
		}
		if limit > 0 {
			query["limit"] = []string{strconv.Itoa(limit)}
		}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: opID,
		PathParams:  map[string]string{"projectId": projectID},
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// JobsOverview 查询数据中心项目计算任务概览。
func JobsOverview(ctx context.Context, exec *executor.Executor, projectInput, account string) (*executor.Result, any, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "data", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "data.jobs.overview",
		PathParams:  map[string]string{"projectId": projectID},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Ask 向数据中心发起自然语言指标问答（POST /v1/ask，只读语义）。
func Ask(ctx context.Context, exec *executor.Executor, projectInput, question, account string) (*executor.Result, any, error) {
	q := strings.TrimSpace(question)
	if q == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_question", "请通过 --question 提供自然语言数据问题（最多 300 字符）", "")
	}
	if len([]rune(q)) > 300 {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "question_too_long", "自然语言问题不能超过 300 字符", "")
	}
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "data", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "data.ask",
		PathParams:  map[string]string{"projectId": projectID},
		Body:        map[string]any{"question": q},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}
