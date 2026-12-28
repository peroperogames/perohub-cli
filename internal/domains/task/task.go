package task

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// TaskUser 对应任务响应中的用户对象。
type TaskUser struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	Avatar      string `json:"avatar,omitempty"`
	RoleSummary string `json:"role_summary,omitempty"`
}

// TaskVersion 对应任务版本对象。
type TaskVersion struct {
	ID      string `json:"id"`
	ScopeID string `json:"scope_id,omitempty"`
	Name    string `json:"name"`
}

// TaskItem 对应 /v1/task/tasks 与 /v1/task/tasks/:id 的任务对象。
type TaskItem struct {
	ID                      string         `json:"id"`
	ScopeID                 string         `json:"scope_id"`
	TaskNo                  string         `json:"task_no"`
	Title                   string         `json:"title"`
	CreatorID               string         `json:"creator_id"`
	Creator                 *TaskUser      `json:"creator,omitempty"`
	ParentID                *string        `json:"parent_id"`
	PredecessorID           *string        `json:"predecessor_id"`
	Status                  string         `json:"status"`
	VersionID               *string        `json:"version_id"`
	Version                 *TaskVersion   `json:"version,omitempty"`
	StartDate               *string        `json:"start_date"`
	EndDate                 *string        `json:"end_date"`
	StartDateMode           string         `json:"start_date_mode"`
	EndDateMode             string         `json:"end_date_mode"`
	Description             any            `json:"description"`
	Outcome                 any            `json:"outcome"`
	SortOrder               int            `json:"sort_order"`
	LockVersion             int64          `json:"lock_version"`
	Assignees               []TaskUser     `json:"assignees"`
	IsContext               bool           `json:"is_context"`
	HasChildren             bool           `json:"has_children"`
	ChildrenCount           int            `json:"children_count"`
	UnfinishedChildrenCount int            `json:"unfinished_children_count"`
	AvailableActions        []string       `json:"available_actions"`
	ActionConstraints       map[string]any `json:"action_constraints"`
	Permissions             map[string]any `json:"permissions"`
}

// ListOptions 配置 task +list（严格区分跨项目 mine=true 与项目内 scope_id+assignee_ids）。
type ListOptions struct {
	Project     string
	AllProjects bool
	Mine        bool
	Assignee    string
	Version     string
	Statuses    []string
	Query       string
	GroupBy     string
	SortBy      string
	SortOrder   string
	Cursor      string
	PageSize    int
	Account     string
}

// ListResult 是 task +list 的结构化结果（明确剥离 is_context=true 祖先节点不计入匹配数）。
type ListResult struct {
	Mode          string     `json:"mode"` // project_scoped | cross_project_mine
	ProjectID     string     `json:"projectId,omitempty"`
	MatchedCount  int        `json:"matchedCount"`
	ContextCount  int        `json:"contextCount"`
	Total         int        `json:"total"`
	NextCursor    string     `json:"nextCursor,omitempty"`
	Tasks         []TaskItem `json:"tasks"`
	ContextNodes  []TaskItem `json:"contextNodes,omitempty"`
	Groups        []any      `json:"groups,omitempty"`
}

var rePositiveInt = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// List 执行任务只读查询：
// 1) 传 --project + --mine 时绝不发 mine=true（服务端会忽略 scope_id/group_by），而是发 scope_id + assignee_ids=<selfUserId>；
// 2) 仅 --all-projects --mine（不传 --project）时才发 mine=true；
// 3) 永不把 GET /tasks/user/{id} 作为默认同事任务查询（该接口不校验范围可见性）；
// 4) 过滤 is_context=true 节点，不将其混入 matchedCount。
func List(ctx context.Context, exec *executor.Executor, opts ListOptions) (*executor.Result, *ListResult, error) {
	query := map[string][]string{}
	mode := "project_scoped"
	var projectID string

	if strings.TrimSpace(opts.Project) != "" {
		if opts.AllProjects {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "conflicting_scope_flags",
				"--project 与 --all-projects 不能同时使用", "")
		}
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "task", opts.Project, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		projectID = pid
		// 遵守 task.md 规范：先核对项目范围访问权限 GET /access
		if err := ensureTaskAccess(ctx, exec, projectID, opts.Account); err != nil {
			return nil, nil, err
		}
		query["scope_id"] = []string{projectID}

		if opts.Mine {
			// 关键约束：mine=true 会让后端忽略 scope_id 与 group_by！
			// 因此查“我在某项目的任务”必须用 scope_id + 本人 assignee_ids。
			meRes, err := exec.Invoke(ctx, executor.Request{
				OperationID: "host.me",
				Account:     opts.Account,
			})
			if err != nil {
				return nil, nil, err
			}
			query["assignee_ids"] = append(query["assignee_ids"], meRes.User.UserID)
		}
	} else if opts.AllProjects && opts.Mine {
		if strings.TrimSpace(opts.Assignee) != "" {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "assignee_requires_project",
				"查询他人任务必须指定 --project（禁止使用无范围可见性校验的 /tasks/user/{id}）", "")
		}
		mode = "cross_project_mine"
		query["mine"] = []string{"true"}
	} else {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_task_scope",
			"请通过 --project <项目名或ID> 指定项目范围；若需跨全部可查看项目查本人任务，请显式传 --all-projects --mine", "")
	}

	if strings.TrimSpace(opts.Assignee) != "" {
		u, err := resolver.ResolveUserID(ctx, exec, opts.Assignee, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		query["assignee_ids"] = append(query["assignee_ids"], u.UserID)
	}

	if strings.TrimSpace(opts.Version) != "" {
		verID, err := resolveVersionID(ctx, exec, projectID, opts.Version, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		query["version_ids"] = []string{verID}
	}

	for _, st := range opts.Statuses {
		for _, part := range strings.Split(st, ",") {
			p := strings.TrimSpace(part)
			if p != "" {
				// 遵守 task.md 规范：查询数组重复参数名，不用逗号拼接。
				query["statuses"] = append(query["statuses"], p)
			}
		}
	}
	if strings.TrimSpace(opts.Query) != "" {
		query["q"] = []string{strings.TrimSpace(opts.Query)}
	}
	if strings.TrimSpace(opts.GroupBy) != "" && mode != "cross_project_mine" {
		query["group_by"] = []string{strings.TrimSpace(opts.GroupBy)}
	}
	if strings.TrimSpace(opts.SortBy) != "" {
		query["sort_by"] = []string{strings.TrimSpace(opts.SortBy)}
	}
	if strings.TrimSpace(opts.SortOrder) != "" {
		query["sort_order"] = []string{strings.TrimSpace(opts.SortOrder)}
	}
	if strings.TrimSpace(opts.Cursor) != "" {
		query["cursor"] = []string{strings.TrimSpace(opts.Cursor)}
	}
	if opts.PageSize > 0 {
		query["page_size"] = []string{strconv.Itoa(opts.PageSize)}
	}

	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "task.list",
		QueryParams: query,
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}

	var payload struct {
		Tasks        []TaskItem `json:"tasks"`
		Groups       []any      `json:"groups"`
		Total        int        `json:"total"`
		MatchedCount int        `json:"matched_count"`
		NextCursor   string     `json:"next_cursor"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析任务列表失败: %w", err)
	}

	matched := make([]TaskItem, 0, len(payload.Tasks))
	var contextNodes []TaskItem
	for _, t := range payload.Tasks {
		if t.IsContext {
			contextNodes = append(contextNodes, t)
		} else {
			matched = append(matched, t)
		}
	}
	matchedCount := payload.MatchedCount
	if matchedCount == 0 && len(matched) > 0 {
		matchedCount = len(matched)
	}
	total := payload.Total
	if total == 0 {
		total = matchedCount
	}
	return res, &ListResult{
		Mode:         mode,
		ProjectID:    projectID,
		MatchedCount: matchedCount,
		ContextCount: len(contextNodes),
		Total:        total,
		NextCursor:   payload.NextCursor,
		Tasks:        matched,
		ContextNodes: contextNodes,
		Groups:       payload.Groups,
	}, nil
}

// Get 获取单个任务详情（含 description、outcome 与乐观锁 lock_version）。
func Get(ctx context.Context, exec *executor.Executor, taskID, account string) (*executor.Result, *TaskItem, error) {
	id := strings.TrimSpace(taskID)
	if !rePositiveInt.MatchString(id) {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_task_id",
			fmt.Sprintf("任务 ID %q 必须为正整数字符串", taskID), "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "task.get",
		PathParams:  map[string]string{"id": id},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var item TaskItem
	if err := json.Unmarshal(res.Data, &item); err != nil {
		return nil, nil, fmt.Errorf("解析任务详情失败: %w", err)
	}
	return res, &item, nil
}

// DependencyEdge 表示任务前置 -> 后继依赖边。
type DependencyEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// BlockedTaskInfo 描述被未完成前置任务阻塞的卡点任务。
type BlockedTaskInfo struct {
	TaskID        string   `json:"taskId"`
	TaskNo        string   `json:"taskNo"`
	Title         string   `json:"title"`
	Status        string   `json:"status"`
	BlockedByIDs  []string `json:"blockedByIds"`
	BlockedByInfo []string `json:"blockedBy"`
}

// GraphResult 是 task +graph 的结构化结果，附带自动计算的前置阻塞卡点摘要。
type GraphResult struct {
	ProjectID       string            `json:"projectId"`
	NodeCount       int               `json:"nodeCount"`
	EdgeCount       int               `json:"edgeCount"`
	BlockedCount    int               `json:"blockedCount"`
	BlockedTasks    []BlockedTaskInfo `json:"blockedTasks"`
	Nodes           []TaskItem        `json:"nodes"`
	DependencyEdges []DependencyEdge  `json:"dependencyEdges"`
}

// Graph 查询项目节点依赖图并自动识别被未完成前置任务阻塞的卡点任务。
func Graph(ctx context.Context, exec *executor.Executor, projectInput, rootTaskID, account string) (*executor.Result, *GraphResult, error) {
	projectID, _, err := resolver.ResolveProjectID(ctx, exec, "task", projectInput, account)
	if err != nil {
		return nil, nil, err
	}
	if err := ensureTaskAccess(ctx, exec, projectID, account); err != nil {
		return nil, nil, err
	}
	query := map[string][]string{"scope_id": {projectID}}
	if strings.TrimSpace(rootTaskID) != "" {
		query["root_task_id"] = []string{strings.TrimSpace(rootTaskID)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "task.graph",
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Nodes           []TaskItem       `json:"nodes"`
		DependencyEdges []DependencyEdge `json:"dependency_edges"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析节点图失败: %w", err)
	}

	nodeMap := make(map[string]TaskItem, len(payload.Nodes))
	for _, n := range payload.Nodes {
		nodeMap[n.ID] = n
	}
	// 计算每个任务被哪些尚未 done 的前置任务卡住
	blockers := map[string][]TaskItem{}
	for _, edge := range payload.DependencyEdges {
		src, okSrc := nodeMap[edge.Source]
		tgt, okTgt := nodeMap[edge.Target]
		if !okSrc || !okTgt {
			continue
		}
		if tgt.Status != "done" && src.Status != "done" {
			blockers[tgt.ID] = append(blockers[tgt.ID], src)
		}
	}
	var blocked []BlockedTaskInfo
	for _, n := range payload.Nodes {
		srcs := blockers[n.ID]
		if len(srcs) == 0 {
			continue
		}
		var ids, labels []string
		for _, s := range srcs {
			ids = append(ids, s.ID)
			labels = append(labels, fmt.Sprintf("%s %s [%s]", s.TaskNo, s.Title, s.Status))
		}
		blocked = append(blocked, BlockedTaskInfo{
			TaskID:        n.ID,
			TaskNo:        n.TaskNo,
			Title:         n.Title,
			Status:        n.Status,
			BlockedByIDs:  ids,
			BlockedByInfo: labels,
		})
	}
	return res, &GraphResult{
		ProjectID:       projectID,
		NodeCount:       len(payload.Nodes),
		EdgeCount:       len(payload.DependencyEdges),
		BlockedCount:    len(blocked),
		BlockedTasks:    blocked,
		Nodes:           payload.Nodes,
		DependencyEdges: payload.DependencyEdges,
	}, nil
}

func ensureTaskAccess(ctx context.Context, exec *executor.Executor, projectID, account string) error {
	_, err := exec.Invoke(ctx, executor.Request{
		OperationID: "task.access",
		QueryParams: map[string][]string{"scope_id": {projectID}},
		Account:     account,
	})
	return err
}

func resolveVersionID(ctx context.Context, exec *executor.Executor, projectID, input, account string) (string, error) {
	raw := strings.TrimSpace(input)
	if rePositiveInt.MatchString(raw) {
		return raw, nil
	}
	if projectID == "" {
		return "", output.NewError(output.ExitValidation, "validation", "version_name_requires_project",
			fmt.Sprintf("按版本名称 %q 筛选时必须指定 --project（或直接使用数字 version_id）", raw), "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "task.versions.list",
		QueryParams: map[string][]string{"scope_id": {projectID}},
		Account:     account,
	})
	if err != nil {
		return "", err
	}
	var payload struct {
		Versions []TaskVersion `json:"versions"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return "", err
	}
	var matches []TaskVersion
	for _, v := range payload.Versions {
		if strings.EqualFold(strings.TrimSpace(v.Name), raw) {
			matches = append(matches, v)
		}
	}
	if len(matches) == 1 {
		return matches[0].ID, nil
	}
	if len(matches) > 1 {
		return "", output.NewError(output.ExitValidation, "validation", "ambiguous_version",
			fmt.Sprintf("版本名 %q 匹配多个版本，请改用数字 version_id", raw), "")
	}
	return "", output.NewError(output.ExitValidation, "not_found", "version_not_found",
		fmt.Sprintf("项目 %s 中未找到名为 %q 的版本", projectID, raw), "")
}
