package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

const MaxGrantItems = 50

// ProjectEnvironment 描述项目在运营后台已绑定的单个 POS 环境。
type ProjectEnvironment struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	PosID      string `json:"posId"`
	Production bool   `json:"production"`
}

// InventoryItem 描述玩家背包中的单条物品记录。
type InventoryItem struct {
	ItemID   string `json:"itemId"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Quantity int64  `json:"quantity"`
}

// GrantItemSpec 表示单条发道具请求项。
type GrantItemSpec struct {
	Slug     string `json:"slug"`
	Quantity int64  `json:"quantity"`
}

// Envs 列出项目在运营后台已绑定的 POS 环境与 production 标识。
func Envs(ctx context.Context, exec *executor.Executor, projectInput, account string) (*executor.Result, string, []ProjectEnvironment, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "admin", projectInput, account)
	if err != nil {
		return nil, "", nil, err
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "admin.project.environments",
		PathParams:  map[string]string{"projectId": projectID},
		Account:     account,
	})
	if err != nil {
		return nil, "", nil, err
	}
	var payload struct {
		Environments []ProjectEnvironment `json:"environments"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, "", nil, fmt.Errorf("解析项目环境绑定失败: %w", err)
	}
	return res, projectID, payload.Environments, nil
}

// ResolveEnvironment 实时拉取项目环境绑定，并按 ID 或 label 解析唯一目标环境。
func ResolveEnvironment(ctx context.Context, exec *executor.Executor, projectInput, envInput, account string) (string, *ProjectEnvironment, error) {
	if strings.TrimSpace(envInput) == "" {
		return "", nil, output.NewError(output.ExitValidation, "validation", "missing_env",
			"请通过 --env <环境ID或名称> 指定目标环境", "可先运行 perohub-cli admin +envs --project <项目> 查看可用环境")
	}
	_, projectID, envs, err := Envs(ctx, exec, projectInput, account)
	if err != nil {
		return "", nil, err
	}
	raw := strings.TrimSpace(envInput)
	var matches []ProjectEnvironment
	for _, e := range envs {
		if strings.EqualFold(e.ID, raw) || strings.EqualFold(e.Label, raw) {
			matches = append(matches, e)
		}
	}
	if len(matches) == 1 {
		return projectID, &matches[0], nil
	}
	if len(matches) > 1 {
		var desc []string
		for _, m := range matches {
			desc = append(desc, fmt.Sprintf("%s(id=%s, production=%v)", m.Label, m.ID, m.Production))
		}
		return "", nil, output.NewError(output.ExitValidation, "validation", "ambiguous_env",
			fmt.Sprintf("环境 %q 匹配多个绑定环境：%s", raw, strings.Join(desc, "，")),
			"请使用精确环境 ID")
	}
	return "", nil, output.NewError(output.ExitValidation, "not_found", "environment_not_found",
		fmt.Sprintf("项目 %s 下未找到名为 %q 的已绑定环境", projectID, raw),
		"请运行 perohub-cli admin +envs --project "+projectID+" 查看已绑定环境")
}

// PlayerSearchOptions 配置 admin +player-search。
type PlayerSearchOptions struct {
	Project string
	Env     string
	Field   string
	Value   string
	Start   int
	Count   int
	Account string
}

// PlayerSearch 在指定项目与环境中只读检索玩家（POST /players/search）。
func PlayerSearch(ctx context.Context, exec *executor.Executor, opts PlayerSearchOptions) (*executor.Result, map[string]any, error) {
	projectID, env, err := ResolveEnvironment(ctx, exec, opts.Project, opts.Env, opts.Account)
	if err != nil {
		return nil, nil, err
	}
	if (opts.Field == "") != (opts.Value == "") {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "field_value_pair_required",
			"--field 与 --value 必须成对提供或同时省略", "")
	}
	body := map[string]any{"start": opts.Start}
	if opts.Count > 0 {
		body["count"] = opts.Count
	}
	if opts.Field != "" {
		body["field"] = opts.Field
		body["value"] = opts.Value
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "admin.players.search",
		PathParams:  map[string]string{"projectId": projectID, "environmentId": env.ID},
		Body:        body,
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}
	var data map[string]any
	_ = json.Unmarshal(res.Data, &data)
	data["projectId"] = projectID
	data["environment"] = env
	return res, data, nil
}

// InventoryOptions 配置 admin +inventory。
type InventoryOptions struct {
	Project  string
	Env      string
	PlayerID string
	Start    int
	Count    int
	Account  string
}

// InventoryResult 是玩家背包查询结果。
type InventoryResult struct {
	ProjectID   string              `json:"projectId"`
	Environment *ProjectEnvironment `json:"environment"`
	PlayerID    string              `json:"playerId"`
	Start       int                 `json:"start"`
	Total       int                 `json:"total"`
	Items       []InventoryItem     `json:"items"`
}

// Inventory 查询玩家当前背包内容。
func Inventory(ctx context.Context, exec *executor.Executor, opts InventoryOptions) (*executor.Result, *InventoryResult, error) {
	if strings.TrimSpace(opts.PlayerID) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_player_id", "请通过 --player-id 指定玩家 ID", "")
	}
	projectID, env, err := ResolveEnvironment(ctx, exec, opts.Project, opts.Env, opts.Account)
	if err != nil {
		return nil, nil, err
	}
	return fetchInventoryWithEnv(ctx, exec, projectID, env, opts.PlayerID, opts.Start, opts.Count, opts.Account)
}

func fetchInventoryWithEnv(ctx context.Context, exec *executor.Executor, projectID string, env *ProjectEnvironment, playerID string, start, count int, account string) (*executor.Result, *InventoryResult, error) {
	query := map[string][]string{}
	if start > 0 {
		query["start"] = []string{strconv.Itoa(start)}
	}
	if count > 0 {
		query["count"] = []string{strconv.Itoa(count)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "admin.players.inventory",
		PathParams: map[string]string{
			"projectId":     projectID,
			"environmentId": env.ID,
			"userId":        strings.TrimSpace(playerID),
		},
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Items []InventoryItem `json:"items"`
		Start int             `json:"start"`
		Total int             `json:"total"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析玩家背包失败: %w", err)
	}
	return res, &InventoryResult{
		ProjectID:   projectID,
		Environment: env,
		PlayerID:    strings.TrimSpace(playerID),
		Start:       payload.Start,
		Total:       payload.Total,
		Items:       payload.Items,
	}, nil
}

// GrantOptions 配置 admin +grant（测试服发道具完整闭环）。
type GrantOptions struct {
	Project      string
	Env          string
	PlayerID     string
	Items        []GrantItemSpec
	Reason       string
	DryRun       bool
	ConfirmToken string
	Account      string
}

// GrantDelta 描述发道具后的读回背包变化核对结果。
type GrantDelta struct {
	Slug          string `json:"slug"`
	RequestedQty  int64  `json:"requestedQuantity"`
	VerifiedAfter *int64 `json:"verifiedQuantityAfter,omitempty"`
}

// GrantResult 是 admin +grant 执行并自动读回背包后的完整结果。
type GrantResult struct {
	ProjectID      string              `json:"projectId"`
	Environment    *ProjectEnvironment `json:"environment"`
	PlayerID       string              `json:"playerId"`
	CommandID      string              `json:"commandId"`
	Outcome        string              `json:"outcome"`
	Reason         string              `json:"reason"`
	GrantedItems   []GrantItemSpec     `json:"grantedItems"`
	GrantReply     any                 `json:"grantReply"`
	InventoryAfter []InventoryItem     `json:"inventoryAfter"`
	Verification   []GrantDelta        `json:"verification"`
}

// Grant 实现测试服发道具两阶段安全闭环：
// 阶段 1（--dry-run 或缺 --confirm）：实时查环境与绑定（拒绝生产）+ 读当前背包快照 -> 返回 exit 10 + 绑定 confirmToken；
// 阶段 2（--confirm <token>）：实时重拉环境绑定校验未漂移 -> 用锁定 commandId 发放 -> 自动读回最新背包核对增量。
func Grant(ctx context.Context, exec *executor.Executor, opts GrantOptions) (*executor.Result, *GrantResult, error) {
	// 模式 A：仅凭 --confirm <token> 执行确认后的发放（并实时重新拉取环境绑定校验未漂移！）
	if strings.TrimSpace(opts.ConfirmToken) != "" && !opts.DryRun {
		stored, err := exec.ConfirmStore.LoadAndVerify(opts.ConfirmToken)
		if err != nil {
			return nil, nil, err
		}
		if stored.OperationID != "admin.economy.deposit" {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "confirm_operation_mismatch",
				fmt.Sprintf("确认凭据绑定的是操作 %q，不能用于 admin +grant", stored.OperationID), "")
		}

		// 强制实时重新拉取项目环境绑定，检查 environmentId/posId/production 在预览之后是否发生漂移！
		projectID, liveEnv, err := ResolveEnvironment(ctx, exec, stored.ProjectID, stored.EnvironmentID, opts.Account)
		if err != nil {
			_ = exec.ConfirmStore.MarkConsumed(stored.TokenID)
			return nil, nil, output.NewError(output.ExitError, "conflict", "confirm_target_drifted",
				fmt.Sprintf("确认前实时复核环境绑定失败（%v），确认凭据已作废", err),
				"请重新运行 admin +grant --dry-run 核对最新环境绑定")
		}

		res, err := exec.Invoke(ctx, executor.Request{
			OperationID:  "admin.economy.deposit",
			PathParams:   stored.PathParams,
			QueryParams:  stored.QueryParams,
			Body:         stored.Body,
			Account:      opts.Account,
			ConfirmToken: opts.ConfirmToken,
			Target: executor.TargetContext{
				ProjectID:           projectID,
				EnvironmentID:       liveEnv.ID,
				EnvironmentLabel:    liveEnv.Label,
				PosID:               liveEnv.PosID,
				Production:          liveEnv.Production,
				EnvironmentResolved: true,
			},
		})
		if err != nil {
			return nil, nil, err
		}

		playerID := stored.PathParams["userId"]
		reason, _ := stored.Body["reason"].(string)
		grantedSpecs := extractGrantItems(stored.Body["items"])

		var grantReply any
		_ = json.Unmarshal(res.Data, &grantReply)

		// 自动读回最新背包以验证发放变化
		_, invAfter, invErr := fetchInventoryWithEnv(ctx, exec, projectID, liveEnv, playerID, 0, 100, opts.Account)
		var afterItems []InventoryItem
		if invErr == nil && invAfter != nil {
			afterItems = invAfter.Items
		} else if invErr != nil {
			res.Warnings = append(res.Warnings, output.Warning{
				Code:    "readback_inventory_failed",
				Message: fmt.Sprintf("道具已发放（commandId=%s），但自动读回背包校验失败：%v", res.CommandID, invErr),
				Hint:    "请手动运行 perohub-cli admin +inventory 复核背包",
			})
		}

		verifications := verifyInventoryAfter(grantedSpecs, afterItems)
		return res, &GrantResult{
			ProjectID:      projectID,
			Environment:    liveEnv,
			PlayerID:       playerID,
			CommandID:      res.CommandID,
			Outcome:        res.Outcome,
			Reason:         reason,
			GrantedItems:   grantedSpecs,
			GrantReply:     grantReply,
			InventoryAfter: afterItems,
			Verification:   verifications,
		}, nil
	}

	// 模式 B：预览与生成 confirmToken（exit 10）
	if strings.TrimSpace(opts.PlayerID) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_player_id", "请通过 --player-id 指定目标玩家 ID", "")
	}
	if strings.TrimSpace(opts.Reason) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_reason", "发放道具必须提供审计原因 --reason", "")
	}
	if err := validateGrantItems(opts.Items); err != nil {
		return nil, nil, err
	}

	projectID, liveEnv, err := ResolveEnvironment(ctx, exec, opts.Project, opts.Env, opts.Account)
	if err != nil {
		return nil, nil, err
	}
	// 硬拦截生产环境，早于背包预览即拒绝
	if liveEnv.Production {
		return nil, nil, output.NewError(output.ExitPermission, "authorization", "test_environment_only",
			fmt.Sprintf("目标环境 %q（id=%s）为生产环境（production=true），admin +grant 仅限测试服（testOnly）且首版硬关闭生产写操作", liveEnv.Label, liveEnv.ID),
			"请切换到非生产测试服环境；可运行 perohub-cli admin +envs 查看各环境 production 标识")
	}

	// 预览前先只读拉取玩家当前背包，向用户展示发前数量快照
	_, invBefore, _ := fetchInventoryWithEnv(ctx, exec, projectID, liveEnv, opts.PlayerID, 0, 100, opts.Account)
	beforeMap := map[string]int64{}
	if invBefore != nil {
		for _, it := range invBefore.Items {
			if it.Slug != "" {
				beforeMap[it.Slug] = it.Quantity
			}
		}
	}

	itemsBody := make([]map[string]any, 0, len(opts.Items))
	previewItems := make([]map[string]any, 0, len(opts.Items))
	for _, it := range opts.Items {
		itemsBody = append(itemsBody, map[string]any{
			"slug":     it.Slug,
			"quantity": it.Quantity,
		})
		curQty := beforeMap[it.Slug]
		previewItems = append(previewItems, map[string]any{
			"slug":            it.Slug,
			"grantQuantity":   it.Quantity,
			"currentQuantity": curQty,
			"expectedAfter":   curQty + it.Quantity,
		})
	}

	// 调用单一执行内核：因 DryRun=true / ConfirmToken=""，执行内核会签发绑定 confirmToken 并返回 exit 10
	_, err = exec.Invoke(ctx, executor.Request{
		OperationID: "admin.economy.deposit",
		PathParams: map[string]string{
			"projectId":     projectID,
			"environmentId": liveEnv.ID,
			"userId":        strings.TrimSpace(opts.PlayerID),
		},
		Body: map[string]any{
			"items":  itemsBody,
			"reason": strings.TrimSpace(opts.Reason),
		},
		Account: opts.Account,
		DryRun:  true,
		PreviewExtra: map[string]any{
			"playerId":        strings.TrimSpace(opts.PlayerID),
			"inventoryBefore": previewItems,
		},
		Target: executor.TargetContext{
			ProjectID:           projectID,
			EnvironmentID:       liveEnv.ID,
			EnvironmentLabel:    liveEnv.Label,
			PosID:               liveEnv.PosID,
			Production:          liveEnv.Production,
			EnvironmentResolved: true,
		},
	})
	return nil, nil, err
}

func validateGrantItems(items []GrantItemSpec) error {
	if len(items) == 0 {
		return output.NewError(output.ExitValidation, "validation", "missing_items",
			"请至少通过 --item <slug> --quantity <数量> 指定一种待发放道具", "")
	}
	if len(items) > MaxGrantItems {
		return output.NewError(output.ExitValidation, "validation", "too_many_items",
			fmt.Sprintf("单次最多发放 %d 种道具，当前为 %d 种", MaxGrantItems, len(items)), "")
	}
	seen := map[string]bool{}
	for _, it := range items {
		slug := strings.TrimSpace(it.Slug)
		if slug == "" {
			return output.NewError(output.ExitValidation, "validation", "invalid_item_slug", "道具 slug 不能为空", "")
		}
		if seen[slug] {
			return output.NewError(output.ExitValidation, "validation", "inventory_item_repeated",
				fmt.Sprintf("道具 slug %q 重复，单次发放每种道具只能出现一次", slug), "")
		}
		seen[slug] = true
		if it.Quantity < 1 || it.Quantity > 1_000_000_000 {
			return output.NewError(output.ExitValidation, "validation", "inventory_quantity_invalid",
				fmt.Sprintf("道具 %q 的数量 %d 非法，必须在 1 到 1000000000 之间", slug, it.Quantity), "")
		}
	}
	return nil
}

func extractGrantItems(raw any) []GrantItemSpec {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []GrantItemSpec
	_ = json.Unmarshal(b, &out)
	return out
}

func verifyInventoryAfter(requested []GrantItemSpec, after []InventoryItem) []GrantDelta {
	bySlug := map[string]int64{}
	for _, it := range after {
		if it.Slug != "" {
			bySlug[it.Slug] = it.Quantity
		}
	}
	out := make([]GrantDelta, 0, len(requested))
	for _, req := range requested {
		d := GrantDelta{
			Slug:         req.Slug,
			RequestedQty: req.Quantity,
		}
		if qty, ok := bySlug[req.Slug]; ok {
			q := qty
			d.VerifiedAfter = &q
		}
		out = append(out, d)
	}
	return out
}
