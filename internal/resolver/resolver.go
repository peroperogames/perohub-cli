package resolver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// ProjectItem 表示 Perohub 底座返回的项目基础信息。
type ProjectItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DirectoryUser 表示 Perohub 通讯录检索返回的用户信息。
type DirectoryUser struct {
	UserID      string  `json:"userId"`
	DisplayName string  `json:"displayName"`
	Department  *string `json:"department,omitempty"`
	JobTitle    *string `json:"jobTitle,omitempty"`
}

// InspectResult 是 `perohub-cli inspect --url` 的结构化解析输出。
type InspectResult struct {
	URL                string   `json:"url"`
	Origin             string   `json:"origin"`
	Module             string   `json:"module"`
	ProjectID          string   `json:"projectId,omitempty"`
	DirID              string   `json:"dirId,omitempty"`
	FileID             string   `json:"fileId,omitempty"`
	VersionTs          string   `json:"versionTs,omitempty"`
	TaskID             string   `json:"taskId,omitempty"`
	EnvironmentID      string   `json:"environmentId,omitempty"`
	PlayerID           string   `json:"playerId,omitempty"`
	RecommendedProfile string   `json:"recommendedProfile,omitempty"`
	SuggestedCommands  []string `json:"suggestedCommands,omitempty"`
}

var reDigits = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// ResolveProjectID 将用户输入（数字项目 ID 或不区分大小写的项目名）解析为精确 projectId。
func ResolveProjectID(ctx context.Context, exec *executor.Executor, moduleID, input, account string) (string, string, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return "", "", output.NewError(output.ExitValidation, "validation", "missing_project",
			"缺少项目标识（请传入 --project <项目名或ID> 或先运行 perohub-cli context use --project <项目名>）", "")
	}
	if reDigits.MatchString(raw) {
		return raw, "", nil
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.projects.list",
		PathParams:  map[string]string{"moduleId": moduleID},
		Account:     account,
	})
	if err != nil {
		return "", "", err
	}
	var payload struct {
		Projects []ProjectItem `json:"projects"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return "", "", fmt.Errorf("解析项目列表失败: %w", err)
	}
	var exact []ProjectItem
	var fuzzy []ProjectItem
	lower := strings.ToLower(raw)
	for _, p := range payload.Projects {
		if strings.EqualFold(p.Name, raw) || p.ID == raw {
			exact = append(exact, p)
		} else if strings.Contains(strings.ToLower(p.Name), lower) {
			fuzzy = append(fuzzy, p)
		}
	}
	if len(exact) == 1 {
		return exact[0].ID, exact[0].Name, nil
	}
	candidates := exact
	if len(candidates) == 0 {
		candidates = fuzzy
	}
	if len(candidates) == 1 {
		return candidates[0].ID, candidates[0].Name, nil
	}
	if len(candidates) > 1 {
		var labels []string
		for _, c := range candidates {
			labels = append(labels, fmt.Sprintf("%s (id=%s)", c.Name, c.ID))
		}
		return "", "", output.NewError(output.ExitValidation, "validation", "ambiguous_project",
			fmt.Sprintf("项目名 %q 匹配到多个候选项目：%s（已拒绝猜测）", raw, strings.Join(labels, "，")),
			"请传入更精确的项目名称或直接使用数字 --project <id>")
	}
	return "", "", output.NewError(output.ExitValidation, "not_found", "project_not_found",
		fmt.Sprintf("在模块 %q 下未找到名为 %q 的可进入项目", moduleID, raw),
		"请运行 perohub-cli host +projects --module "+moduleID+" 查看可进入的项目列表")
}

// ResolveUserID 将输入（纯数字 userId 或中文姓名）解析为统一十进制字符串 userId；重名时拒绝猜测并列出候选人。
func ResolveUserID(ctx context.Context, exec *executor.Executor, input, account string) (*DirectoryUser, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "missing_user", "缺少用户姓名或 userId", "")
	}
	if reDigits.MatchString(raw) {
		return &DirectoryUser{UserID: raw}, nil
	}
	if strings.HasPrefix(raw, "ou_") {
		return nil, output.NewError(output.ExitValidation, "validation", "feishu_open_id_not_supported",
			fmt.Sprintf("%q 是飞书 open_id，不是 Perohub 统一 userId", raw),
			"请传入中文姓名或十进制数字 userId；可先运行 perohub-cli host +members --query \"姓名\"")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "host.directory.search",
		Body:        map[string]any{"query": raw},
		Account:     account,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Users []DirectoryUser `json:"users"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, fmt.Errorf("解析通讯录搜索结果失败: %w", err)
	}
	var exact []DirectoryUser
	for _, u := range payload.Users {
		if strings.EqualFold(strings.TrimSpace(u.DisplayName), raw) {
			exact = append(exact, u)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = payload.Users
	}
	if len(matches) == 1 {
		return &matches[0], nil
	}
	if len(matches) > 1 {
		var desc []string
		for _, u := range matches {
			dept := ""
			if u.Department != nil && *u.Department != "" {
				dept = "/" + *u.Department
			}
			desc = append(desc, fmt.Sprintf("%s%s (userId=%s)", u.DisplayName, dept, u.UserID))
		}
		return nil, output.NewError(output.ExitValidation, "validation", "ambiguous_user",
			fmt.Sprintf("姓名 %q 匹配到多名成员：%s（已拒绝猜测）", raw, strings.Join(desc, "，")),
			"请改用精确的十进制 userId")
	}
	return nil, output.NewError(output.ExitValidation, "not_found", "user_not_found",
		fmt.Sprintf("未在 Perohub 通讯录中找到活跃成员 %q", raw),
		"请运行 perohub-cli host +members --query \"关键词\" 查找")
}

var (
	reLegacyCreateFile   = regexp.MustCompile(`/create/folder/([0-9]+)/file/([0-9]+)`)
	reLegacyCreateFolder = regexp.MustCompile(`/create/folder/([0-9]+)`)
	reTaskPathID         = regexp.MustCompile(`/tasks?/([0-9]+)`)
	reNewModulePath      = regexp.MustCompile(`^/([a-z][a-z0-9]{0,31})(?:/(.*))?$`)
)

// InspectURL 解析新旧 Perohub 网页链接，提取模块、项目、目录/作品/任务 ID 与建议执行命令。
func InspectURL(rawURL string) (*InspectResult, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_url",
			fmt.Sprintf("无法解析链接 %q", rawURL), "")
	}
	res := &InspectResult{
		URL:    output.RedactURL(rawURL),
		Origin: u.Scheme + "://" + u.Host,
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "test-perohub"):
		res.RecommendedProfile = "test"
	case strings.Contains(host, "perohub.peropero.net"):
		res.RecommendedProfile = "prod"
	case host == "localhost" || host == "127.0.0.1":
		res.RecommendedProfile = "local"
	}

	q := u.Query()
	res.ProjectID = firstParam(q, "project", "projectId", "scope_id")
	res.DirID = firstParam(q, "dir", "dir_id", "folder")
	res.FileID = firstParam(q, "file", "file_id", "artwork")
	res.VersionTs = firstParam(q, "version", "version_ts")
	res.TaskID = firstParam(q, "task", "taskId", "task_id")
	res.EnvironmentID = firstParam(q, "env", "environment", "environmentId")
	res.PlayerID = firstParam(q, "player", "playerId", "userId")

	p := u.Path
	if m := reLegacyCreateFile.FindStringSubmatch(p); len(m) == 3 {
		res.Module = "createhub"
		if res.DirID == "" {
			res.DirID = m[1]
		}
		if res.FileID == "" {
			res.FileID = m[2]
		}
	} else if m := reLegacyCreateFolder.FindStringSubmatch(p); len(m) == 2 {
		res.Module = "createhub"
		if res.DirID == "" {
			res.DirID = m[1]
		}
	} else if m := reNewModulePath.FindStringSubmatch(p); len(m) >= 2 {
		mod := m[1]
		switch mod {
		case "create", "createhub", "assets":
			res.Module = "createhub"
		case "task", "tasks":
			res.Module = "task"
			if tm := reTaskPathID.FindStringSubmatch(p); len(tm) == 2 && res.TaskID == "" {
				res.TaskID = tm[1]
			}
		case "admin":
			res.Module = "admin"
		case "data", "resource", "partner", "personal", "hr", "finance", "music":
			res.Module = mod
		default:
			res.Module = "unknown"
		}
	}

	// 推导推荐命令
	profFlag := ""
	if res.RecommendedProfile != "" {
		profFlag = " --profile " + res.RecommendedProfile
	}
	switch res.Module {
	case "createhub":
		if res.FileID != "" {
			cmd := fmt.Sprintf("perohub-cli%s assets +info --id %s", profFlag, res.FileID)
			pull := fmt.Sprintf("perohub-cli%s assets +pull --id %s --out ./assets", profFlag, res.FileID)
			if res.VersionTs != "" {
				pull += " --version " + res.VersionTs
			}
			res.SuggestedCommands = []string{cmd, pull}
		} else if res.DirID != "" || res.ProjectID != "" {
			targetFlag := ""
			if res.ProjectID != "" {
				targetFlag += " --project " + res.ProjectID
			}
			if res.DirID != "" {
				targetFlag += " --dir-id " + res.DirID
			}
			res.SuggestedCommands = []string{
				fmt.Sprintf("perohub-cli%s assets +list%s", profFlag, targetFlag),
				fmt.Sprintf("perohub-cli%s assets +pull%s --out ./assets --dry-run", profFlag, targetFlag),
			}
		}
	case "task":
		if res.TaskID != "" {
			res.SuggestedCommands = []string{fmt.Sprintf("perohub-cli%s task +get --id %s", profFlag, res.TaskID)}
		}
		if res.ProjectID != "" {
			res.SuggestedCommands = append(res.SuggestedCommands,
				fmt.Sprintf("perohub-cli%s task +list --project %s", profFlag, res.ProjectID),
				fmt.Sprintf("perohub-cli%s task +graph --project %s", profFlag, res.ProjectID),
			)
		}
	case "admin":
		if res.ProjectID != "" {
			res.SuggestedCommands = append(res.SuggestedCommands,
				fmt.Sprintf("perohub-cli%s admin +envs --project %s", profFlag, res.ProjectID),
			)
			if res.EnvironmentID != "" && res.PlayerID != "" {
				res.SuggestedCommands = append(res.SuggestedCommands,
					fmt.Sprintf("perohub-cli%s admin +inventory --project %s --env %s --player-id %s", profFlag, res.ProjectID, res.EnvironmentID, res.PlayerID),
				)
			}
		}
	}
	return res, nil
}

func firstParam(q url.Values, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			return v
		}
	}
	return ""
}
