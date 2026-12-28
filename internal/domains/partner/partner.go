package partner

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// ListOptions 配置 partner +list。
type ListOptions struct {
	Query    string
	Type     string
	Category string
	ListID   string
	Starred  bool
	Page     int
	PageSize int
	Account  string
}

// List 查询拍档名片列表（只读）。
func List(ctx context.Context, exec *executor.Executor, opts ListOptions) (*executor.Result, any, error) {
	query := map[string][]string{}
	if strings.TrimSpace(opts.Query) != "" {
		query["q"] = []string{strings.TrimSpace(opts.Query)}
	}
	if strings.TrimSpace(opts.Type) != "" {
		query["type"] = []string{strings.TrimSpace(opts.Type)}
	}
	if strings.TrimSpace(opts.Category) != "" {
		query["category"] = []string{strings.TrimSpace(opts.Category)}
	}
	if strings.TrimSpace(opts.ListID) != "" {
		query["list_id"] = []string{strings.TrimSpace(opts.ListID)}
	}
	if opts.Starred {
		query["starred"] = []string{"true"}
	}
	if opts.Page > 0 {
		query["page"] = []string{strconv.Itoa(opts.Page)}
	}
	if opts.PageSize > 0 {
		query["page_size"] = []string{strconv.Itoa(opts.PageSize)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "partner.list",
		QueryParams: query,
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Get 获取单个拍档名片详情。
func Get(ctx context.Context, exec *executor.Executor, partnerID, account string) (*executor.Result, any, error) {
	id := strings.TrimSpace(partnerID)
	if id == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_partner_id", "请通过 --id 指定拍档名片 ID", "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "partner.get",
		PathParams:  map[string]string{"id": id},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Lists 列出当前用户可见的拍档清单。
func Lists(ctx context.Context, exec *executor.Executor, account string) (*executor.Result, any, error) {
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "partner.lists.list",
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Comments 分页查询指定拍档名片评论。
func Comments(ctx context.Context, exec *executor.Executor, partnerID string, page, pageSize int, account string) (*executor.Result, any, error) {
	id := strings.TrimSpace(partnerID)
	if id == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_partner_id", "请通过 --id 指定拍档名片 ID", "")
	}
	query := map[string][]string{}
	if page > 0 {
		query["page"] = []string{strconv.Itoa(page)}
	}
	if pageSize > 0 {
		query["page_size"] = []string{strconv.Itoa(pageSize)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "partner.comments.list",
		PathParams:  map[string]string{"id": id},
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
