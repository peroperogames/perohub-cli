package org

import (
	"context"
	"encoding/json"

	"github.com/peroperogames/perohub-cli/internal/executor"
)

// HRDirectory 查询人事模块员工花名册（平台级只读）。
func HRDirectory(ctx context.Context, exec *executor.Executor, account string) (*executor.Result, any, error) {
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "hr.directory.list",
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// FinanceBudgets 查询财务模块预算列表（平台级只读）。
func FinanceBudgets(ctx context.Context, exec *executor.Executor, account string) (*executor.Result, any, error) {
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "finance.budgets.list",
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}
