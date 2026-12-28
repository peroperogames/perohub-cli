package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	admindom "github.com/peroperogames/perohub-cli/internal/domains/admin"
	assetsdom "github.com/peroperogames/perohub-cli/internal/domains/assets"
	taskdom "github.com/peroperogames/perohub-cli/internal/domains/task"
	"github.com/peroperogames/perohub-cli/internal/output"
)

func newAssetsCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "assets",
		Aliases: []string{"create"},
		Short:   "美术与策划资产检索、详情与本地批量增量拉取（底层对接 CreateHub，平滑兼容未来新 Resource）",
	}

	// assets +list
	var (
		listProject   string
		listDirID     string
		listRecursive bool
		listKeyword   string
		listExts      []string
		listTags      []string
		listPage      int
		listSize      int
	)
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "列出指定项目或目录下的作品列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.List(cmd.Context(), rt.exec, assetsdom.ListOptions{
				Project:   rt.defaultProject(listProject),
				DirID:     listDirID,
				Recursive: listRecursive,
				Keyword:   listKeyword,
				Exts:      listExts,
				Tags:      listTags,
				Page:      listPage,
				Size:      listSize,
				Account:   rt.account,
			})
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(data.Assets))
			for _, a := range data.Assets {
				rows = append(rows, []string{a.ID, a.Title, a.Extension, strconv.FormatInt(a.VersionTs, 10), strconv.FormatInt(a.SizeBytes, 10)})
			}
			count := len(data.Assets)
			total := data.TotalSize
			return rt.writeOK(res, data, &output.Meta{Count: &count, Total: &total}, &output.TableData{
				Headers: []string{"ID", "TITLE", "EXT", "VERSION_TS", "SIZE_BYTES"},
				Rows:    rows,
			})
		},
	}
	listCmd.Flags().StringVar(&listProject, "project", "", "项目名或数字 ID")
	listCmd.Flags().StringVar(&listDirID, "dir-id", "", "目录 ID（省略时默认使用项目根目录）")
	listCmd.Flags().BoolVar(&listRecursive, "recursive", false, "递归列出子目录内的作品")
	listCmd.Flags().StringVar(&listKeyword, "keyword", "", "搜索关键词")
	listCmd.Flags().StringSliceVar(&listExts, "ext", nil, "按扩展名过滤（如 psd,png,spine）")
	listCmd.Flags().StringSliceVar(&listTags, "tag", nil, "按标签过滤")
	listCmd.Flags().IntVar(&listPage, "page", 1, "页码（从 1 开始）")
	listCmd.Flags().IntVar(&listSize, "size", 50, "每页数量")

	// assets +info
	var (
		infoID        string
		infoProject   string
		infoVersion   int64
		infoShortcuts bool
	)
	infoCmd := &cobra.Command{
		Use:   "+info",
		Short: "查看单个作品的详情、历史版本与快捷方式",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Info(cmd.Context(), rt.exec, assetsdom.InfoOptions{
				FileID:           infoID,
				Project:          infoProject,
				VersionTs:        infoVersion,
				IncludeShortcuts: infoShortcuts,
				Account:          rt.account,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	infoCmd.Flags().StringVar(&infoID, "id", "", "作品 ID")
	infoCmd.Flags().StringVar(&infoProject, "project", "", "可选：用于强校验项目归属的项目名或 ID")
	infoCmd.Flags().Int64Var(&infoVersion, "version", 0, "可选：指定版本时间戳")
	infoCmd.Flags().BoolVar(&infoShortcuts, "shortcuts", false, "附带查询关联快捷方式")

	// assets +pull
	var (
		pullProject   string
		pullDirID     string
		pullFileID    string
		pullRecursive bool
		pullExts      []string
		pullTags      []string
		pullKeyword   string
		pullVersion   int64
		pullVariant   string
		pullOutDir    string
		pullForce     bool
		pullDryRun    bool
		pullLimit     int
	)
	pullCmd := &cobra.Command{
		Use:   "+pull",
		Short: "批量或单件安全增量拉取资源到本地目录（含强制下载审计、100710 预警熔断与 SHA-256 manifest）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			proj := pullProject
			if strings.TrimSpace(pullFileID) == "" && strings.TrimSpace(pullDirID) == "" {
				proj = rt.defaultProject(pullProject)
			}
			res, summary, err := assetsdom.Pull(cmd.Context(), rt.exec, assetsdom.PullOptions{
				Project:            proj,
				DirID:              pullDirID,
				FileID:             pullFileID,
				Recursive:          pullRecursive,
				Exts:               pullExts,
				Tags:               pullTags,
				Keyword:            pullKeyword,
				VersionTs:          pullVersion,
				Variant:            pullVariant,
				OutDir:             pullOutDir,
				Force:              pullForce,
				DryRun:             pullDryRun,
				Limit:              pullLimit,
				Account:            rt.account,
				DownloadHTTPClient: deps.DownloadHTTP,
			})
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(summary.Records))
			for _, rec := range summary.Records {
				rows = append(rows, []string{rec.FileID, rec.Status, rec.AuditStatus, rec.RelativePath})
			}
			return rt.writeOK(res, summary, nil, &output.TableData{
				Headers: []string{"FILE_ID", "STATUS", "AUDIT", "RELATIVE_PATH"},
				Rows:    rows,
			})
		},
	}
	pullCmd.Flags().StringVar(&pullProject, "project", "", "项目名或数字 ID")
	pullCmd.Flags().StringVar(&pullDirID, "dir-id", "", "目录 ID")
	pullCmd.Flags().StringVar(&pullFileID, "id", "", "单个作品 ID")
	pullCmd.Flags().BoolVar(&pullRecursive, "recursive", false, "递归拉取子目录文件")
	pullCmd.Flags().StringSliceVar(&pullExts, "ext", nil, "扩展名过滤（如 psd,png）")
	pullCmd.Flags().StringSliceVar(&pullTags, "tag", nil, "标签过滤")
	pullCmd.Flags().StringVar(&pullKeyword, "keyword", "", "关键词过滤")
	pullCmd.Flags().Int64Var(&pullVersion, "version", 0, "指定历史版本时间戳（0 表示最新）")
	pullCmd.Flags().StringVar(&pullVariant, "variant", "original", "拉取变体：original（原件）| preview（预览图）")
	pullCmd.Flags().StringVar(&pullOutDir, "out", "", "输出根目录（所有文件强制原子落盘于此目录内）")
	pullCmd.Flags().BoolVar(&pullForce, "force", false, "允许覆盖本地已修改或未托管的同名文件（慎用）")
	pullCmd.Flags().BoolVar(&pullDryRun, "dry-run", false, "仅预览待拉取清单，不下载也不上报审计")
	pullCmd.Flags().IntVar(&pullLimit, "limit", 200, "单次批量最大拉取作品数上限")

	// assets +mkdir (exit 10 preview -> confirm)
	var (
		mkdirProject string
		mkdirParent  int64
		mkdirName    string
		mkdirDryRun  bool
		mkdirConfirm string
	)
	mkdirCmd := &cobra.Command{
		Use:   "+mkdir",
		Short: "在 CreateHub 新建子目录（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Mkdir(cmd.Context(), rt.exec, rt.defaultProject(mkdirProject), mkdirParent, mkdirName, mkdirDryRun, mkdirConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	mkdirCmd.Flags().StringVar(&mkdirProject, "project", "", "项目名或数字 ID（省略 --parent-id 时用于根目录）")
	mkdirCmd.Flags().Int64Var(&mkdirParent, "parent-id", 0, "父目录 ID")
	mkdirCmd.Flags().StringVar(&mkdirName, "name", "", "新目录名称")
	mkdirCmd.Flags().BoolVar(&mkdirDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	mkdirCmd.Flags().StringVar(&mkdirConfirm, "confirm", "", "使用 --dry-run 签发的 confirmToken 确认执行")

	// assets +rename
	var (
		renameDirID   int64
		renameName    string
		renameDryRun  bool
		renameConfirm string
	)
	renameCmd := &cobra.Command{
		Use:   "+rename",
		Short: "重命名 CreateHub 目录（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.RenameDir(cmd.Context(), rt.exec, renameDirID, renameName, renameDryRun, renameConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	renameCmd.Flags().Int64Var(&renameDirID, "dir-id", 0, "目录 ID")
	renameCmd.Flags().StringVar(&renameName, "name", "", "新名称")
	renameCmd.Flags().BoolVar(&renameDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	renameCmd.Flags().StringVar(&renameConfirm, "confirm", "", "确认凭据")

	// assets +move
	var (
		moveDirID     int64
		moveTargetID  int64
		moveDryRun    bool
		moveConfirm   string
	)
	moveCmd := &cobra.Command{
		Use:   "+move",
		Short: "移动 CreateHub 目录到目标父目录（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.MoveDir(cmd.Context(), rt.exec, moveDirID, moveTargetID, moveDryRun, moveConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	moveCmd.Flags().Int64Var(&moveDirID, "dir-id", 0, "源目录 ID")
	moveCmd.Flags().Int64Var(&moveTargetID, "target-dir-id", 0, "目标父目录 ID")
	moveCmd.Flags().BoolVar(&moveDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	moveCmd.Flags().StringVar(&moveConfirm, "confirm", "", "确认凭据")

	// assets +copy
	var (
		copyDirIDs   []int64
		copyTargetID int64
		copyMode     string
		copyDryRun   bool
		copyConfirm  string
	)
	copyCmd := &cobra.Command{
		Use:   "+copy",
		Short: "复制 CreateHub 目录结构或含资源到目标父目录（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.CopyDir(cmd.Context(), rt.exec, copyDirIDs, copyTargetID, copyMode, copyDryRun, copyConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	copyCmd.Flags().Int64SliceVar(&copyDirIDs, "dir-id", nil, "要复制的目录 ID（可重复或逗号分隔）")
	copyCmd.Flags().Int64Var(&copyTargetID, "target-dir-id", 0, "目标父目录 ID")
	copyCmd.Flags().StringVar(&copyMode, "mode", "structure", "复制模式：structure | structure_resource")
	copyCmd.Flags().BoolVar(&copyDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	copyCmd.Flags().StringVar(&copyConfirm, "confirm", "", "确认凭据")

	// assets +trash
	var (
		trashID      string
		trashType    string
		trashDryRun  bool
		trashConfirm string
	)
	trashCmd := &cobra.Command{
		Use:   "+trash",
		Short: "将作品或目录移入 CreateHub 回收站（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Trash(cmd.Context(), rt.exec, trashID, trashType, trashDryRun, trashConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	trashCmd.Flags().StringVar(&trashID, "id", "", "作品 ID 或目录 ID")
	trashCmd.Flags().StringVar(&trashType, "type", "", "对象类型：file | dir")
	trashCmd.Flags().BoolVar(&trashDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	trashCmd.Flags().StringVar(&trashConfirm, "confirm", "", "确认凭据")

	// assets +tree
	var (
		treeProject string
		treeDirID   string
		treeDepth   int
	)
	treeCmd := &cobra.Command{
		Use:   "+tree",
		Short: "递归展示 CreateHub 项目或子目录树",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Tree(cmd.Context(), rt.exec, rt.defaultProject(treeProject), treeDirID, treeDepth, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	treeCmd.Flags().StringVar(&treeProject, "project", "", "项目名或数字 ID")
	treeCmd.Flags().StringVar(&treeDirID, "dir-id", "", "起始目录 ID（省略时从项目根目录开始）")
	treeCmd.Flags().IntVar(&treeDepth, "depth", 3, "最大递归深度（1-8）")

	// assets +search
	var (
		searchKeyword string
		searchKind    string
		searchImage   string
		searchProject string
		searchPage    int
		searchSize    int
	)
	searchCmd := &cobra.Command{
		Use:   "+search",
		Short: "按关键词搜作品/目录，或通过 --image 以图搜图（支持 multipart）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Search(cmd.Context(), rt.exec, assetsdom.SearchOptions{
				Keyword:   searchKeyword,
				Kind:      searchKind,
				ImagePath: searchImage,
				Project:   searchProject,
				Page:      searchPage,
				Size:      searchSize,
				Account:   rt.account,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	searchCmd.Flags().StringVar(&searchKeyword, "keyword", "", "搜索关键词")
	searchCmd.Flags().StringVar(&searchKind, "kind", "file", "搜索对象：file（作品）| dir（目录）")
	searchCmd.Flags().StringVar(&searchImage, "image", "", "以图搜图：传入本地参考图文件路径")
	searchCmd.Flags().StringVar(&searchProject, "project", "", "可选：限定项目名或数字 ID")
	searchCmd.Flags().IntVar(&searchPage, "page", 1, "页码")
	searchCmd.Flags().IntVar(&searchSize, "size", 20, "每页数量")

	// assets +tags
	var (
		tagsProject string
		tagsSearch  string
		tagsRecent  bool
	)
	tagsCmd := &cobra.Command{
		Use:   "+tags",
		Short: "查询、搜索 CreateHub 标签或查看项目最近标签",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Tags(cmd.Context(), rt.exec, tagsProject, tagsSearch, tagsRecent, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	tagsCmd.Flags().StringVar(&tagsProject, "project", "", "可选：项目名或数字 ID")
	tagsCmd.Flags().StringVar(&tagsSearch, "search", "", "按关键词搜索标签")
	tagsCmd.Flags().BoolVar(&tagsRecent, "recent", false, "获取最近使用的 8 个标签")

	// assets +scores
	var (
		scoresID        string
		scoresVersionTs int64
	)
	scoresCmd := &cobra.Command{
		Use:   "+scores",
		Short: "查看作品 v2 双维度评分详情（视觉表现 + 内容表达）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Scores(cmd.Context(), rt.exec, scoresID, scoresVersionTs, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	scoresCmd.Flags().StringVar(&scoresID, "id", "", "作品 ID")
	scoresCmd.Flags().Int64Var(&scoresVersionTs, "version", 0, "可选：指定版本时间戳（0 表示最新）")

	// assets +recycle-bin
	var (
		rbProject  string
		rbDirsOnly bool
		rbPage     int
		rbSize     int
	)
	rbCmd := &cobra.Command{
		Use:   "+recycle-bin",
		Short: "查看 CreateHub 回收站项目分类或回收站文件列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.RecycleBin(cmd.Context(), rt.exec, rbProject, rbDirsOnly, rbPage, rbSize, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	rbCmd.Flags().StringVar(&rbProject, "project", "", "可选：按项目名或 ID 筛选")
	rbCmd.Flags().BoolVar(&rbDirsOnly, "dirs", false, "仅查看回收站分类目录")
	rbCmd.Flags().IntVar(&rbPage, "page", 1, "页码")
	rbCmd.Flags().IntVar(&rbSize, "size", 20, "每页数量")

	// assets +restore
	var (
		restoreID      int64
		restoreDirID   int64
		restoreDryRun  bool
		restoreConfirm string
	)
	restoreCmd := &cobra.Command{
		Use:   "+restore",
		Short: "从 CreateHub 回收站恢复作品或目录（须经 exit 10 预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.Restore(cmd.Context(), rt.exec, restoreID, restoreDirID, restoreDryRun, restoreConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	restoreCmd.Flags().Int64Var(&restoreID, "id", 0, "回收站条目 ID")
	restoreCmd.Flags().Int64Var(&restoreDirID, "dir-id", 0, "可选：恢复到的目标目录 ID")
	restoreCmd.Flags().BoolVar(&restoreDryRun, "dry-run", false, "预览并生成短期 confirmToken（exit 10）")
	restoreCmd.Flags().StringVar(&restoreConfirm, "confirm", "", "确认凭据")

	// assets +upload-single
	var (
		upFile    string
		upType    int
		upMD5     string
		upDryRun  bool
		upConfirm string
	)
	upCmd := &cobra.Command{
		Use:   "+upload-single",
		Short: "通过 multipart/form-data 直传单个文件至 CreateHub（自动算 MD5，exit 10 绑定文件 SHA-256 确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := assetsdom.UploadSingle(cmd.Context(), rt.exec, upFile, upType, upMD5, upDryRun, upConfirm, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	upCmd.Flags().StringVar(&upFile, "file", "", "待上传的本地文件路径")
	upCmd.Flags().IntVar(&upType, "type", 1, "CreateHub 文件类型枚举值")
	upCmd.Flags().StringVar(&upMD5, "md5", "", "可选：指定 MD5（留空自动计算本地文件 MD5）")
	upCmd.Flags().BoolVar(&upDryRun, "dry-run", false, "预览并生成绑定该文件 SHA-256 的 confirmToken（exit 10）")
	upCmd.Flags().StringVar(&upConfirm, "confirm", "", "确认凭据")

	cmd.AddCommand(listCmd, infoCmd, pullCmd, treeCmd, searchCmd, tagsCmd, scoresCmd, rbCmd, mkdirCmd, renameCmd, moveCmd, copyCmd, trashCmd, restoreCmd, upCmd)
	return cmd
}

func newTaskCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "task",
		Short: "任务排期查询、详情查看与前置依赖卡点分析（MVP v1 只读）",
	}

	// task +list
	var (
		listProject     string
		listAllProjects bool
		listMine        bool
		listAssignee    string
		listVersion     string
		listStatuses    []string
		listQuery       string
		listGroupBy     string
		listSortBy      string
		listSortOrder   string
		listCursor      string
		listPageSize    int
	)
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "查询项目内或跨项目任务列表（自动隔离 mine=true 与 scope_id 语义并过滤 is_context 计数）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			proj := listProject
			if !listAllProjects {
				proj = rt.defaultProject(listProject)
			}
			res, data, err := taskdom.List(cmd.Context(), rt.exec, taskdom.ListOptions{
				Project:     proj,
				AllProjects: listAllProjects,
				Mine:        listMine,
				Assignee:    listAssignee,
				Version:     listVersion,
				Statuses:    listStatuses,
				Query:       listQuery,
				GroupBy:     listGroupBy,
				SortBy:      listSortBy,
				SortOrder:   listSortOrder,
				Cursor:      listCursor,
				PageSize:    listPageSize,
				Account:     rt.account,
			})
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(data.Tasks))
			for _, t := range data.Tasks {
				var names []string
				for _, a := range t.Assignees {
					names = append(names, a.Name)
				}
				rows = append(rows, []string{t.ID, t.TaskNo, t.Status, t.Title, strings.Join(names, ",")})
			}
			count := data.MatchedCount
			total := data.Total
			hasMore := data.NextCursor != ""
			return rt.writeOK(res, data, &output.Meta{Count: &count, Total: &total, HasMore: &hasMore, NextCursor: data.NextCursor}, &output.TableData{
				Headers: []string{"ID", "TASK_NO", "STATUS", "TITLE", "ASSIGNEES"},
				Rows:    rows,
			})
		},
	}
	listCmd.Flags().StringVar(&listProject, "project", "", "项目名或数字 ID")
	listCmd.Flags().BoolVar(&listAllProjects, "all-projects", false, "跨全部可查看项目查询本人任务（需配合 --mine）")
	listCmd.Flags().BoolVar(&listMine, "mine", false, "仅看我负责的任务（带 --project 时自动转为 scope_id + 本人 assignee_ids）")
	listCmd.Flags().StringVar(&listAssignee, "assignee", "", "按负责人姓名或 userId 筛选（项目范围内）")
	listCmd.Flags().StringVar(&listVersion, "version", "", "按版本名或 version_id 筛选")
	listCmd.Flags().StringSliceVar(&listStatuses, "status", nil, "按状态筛选（todo / in-progress / review / done）")
	listCmd.Flags().StringVar(&listQuery, "q", "", "按标题、编号或标签关键词筛选")
	listCmd.Flags().StringVar(&listGroupBy, "group-by", "", "分组维度（status / assignee / version 等）")
	listCmd.Flags().StringVar(&listSortBy, "sort-by", "", "排序字段")
	listCmd.Flags().StringVar(&listSortOrder, "sort-order", "", "排序方向（asc / desc）")
	listCmd.Flags().StringVar(&listCursor, "cursor", "", "分页游标")
	listCmd.Flags().IntVar(&listPageSize, "page-size", 50, "每页根任务数（1-100）")

	// task +get
	var getID string
	getCmd := &cobra.Command{
		Use:   "+get",
		Short: "获取单个任务完整详情（含富文本 description、outcome 与 lock_version）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			id := getID
			if strings.TrimSpace(id) == "" && len(args) > 0 {
				id = args[0]
			}
			res, data, err := taskdom.Get(cmd.Context(), rt.exec, id, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	getCmd.Flags().StringVar(&getID, "id", "", "任务 ID")

	// task +graph
	var (
		graphProject string
		graphRootID  string
	)
	graphCmd := &cobra.Command{
		Use:   "+graph",
		Short: "查看项目任务依赖图并自动识别被未完成前置任务卡住的节点",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := taskdom.Graph(cmd.Context(), rt.exec, rt.defaultProject(graphProject), graphRootID, rt.account)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(data.BlockedTasks))
			for _, b := range data.BlockedTasks {
				rows = append(rows, []string{b.TaskID, b.TaskNo, b.Status, b.Title, strings.Join(b.BlockedByInfo, "; ")})
			}
			count := data.BlockedCount
			return rt.writeOK(res, data, &output.Meta{Count: &count}, &output.TableData{
				Headers: []string{"TASK_ID", "TASK_NO", "STATUS", "TITLE", "BLOCKED_BY"},
				Rows:    rows,
			})
		},
	}
	graphCmd.Flags().StringVar(&graphProject, "project", "", "项目名或数字 ID")
	graphCmd.Flags().StringVar(&graphRootID, "root-task-id", "", "可选：只查看指定任务及其后代子树")

	cmd.AddCommand(listCmd, getCmd, graphCmd)
	return cmd
}

func newAdminCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Perohub 游戏运营后台查询与测试服道具发放闭环（MVP v1 硬关闭所有生产写入）",
	}

	// admin +envs
	var envsProject string
	envsCmd := &cobra.Command{
		Use:   "+envs",
		Short: "列出项目已绑定的 POS 环境、posId 与 production 标识",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, projectID, envs, err := admindom.Envs(cmd.Context(), rt.exec, rt.defaultProject(envsProject), rt.account)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envs))
			for _, e := range envs {
				mode := "TEST"
				if e.Production {
					mode = "PROD (v1 禁写)"
				}
				rows = append(rows, []string{e.ID, e.Label, e.PosID, mode})
			}
			count := len(envs)
			return rt.writeOK(res, map[string]any{"projectId": projectID, "environments": envs}, &output.Meta{Count: &count}, &output.TableData{
				Headers: []string{"ENV_ID", "LABEL", "POS_ID", "MODE"},
				Rows:    rows,
			})
		},
	}
	envsCmd.Flags().StringVar(&envsProject, "project", "", "项目名或数字 ID")

	// admin +player-search
	var (
		psProject string
		psEnv     string
		psField   string
		psValue   string
		psStart   int
		psCount   int
	)
	psCmd := &cobra.Command{
		Use:   "+player-search",
		Short: "在指定项目与环境中检索玩家（只读 POST）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := admindom.PlayerSearch(cmd.Context(), rt.exec, admindom.PlayerSearchOptions{
				Project: rt.defaultProject(psProject),
				Env:     psEnv,
				Field:   psField,
				Value:   psValue,
				Start:   psStart,
				Count:   psCount,
				Account: rt.account,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	psCmd.Flags().StringVar(&psProject, "project", "", "项目名或数字 ID")
	psCmd.Flags().StringVar(&psEnv, "env", "", "环境 ID 或环境名（例如 测试服）")
	psCmd.Flags().StringVar(&psField, "field", "", "可选搜索字段（id / displayName / email / providerId）")
	psCmd.Flags().StringVar(&psValue, "value", "", "可选搜索值（与 --field 成对使用）")
	psCmd.Flags().IntVar(&psStart, "start", 0, "分页偏移")
	psCmd.Flags().IntVar(&psCount, "count", 20, "返回数量")

	// admin +inventory
	var (
		invProject  string
		invEnv      string
		invPlayerID string
		invStart    int
		invCount    int
	)
	invCmd := &cobra.Command{
		Use:   "+inventory",
		Short: "查询玩家当前背包物品列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := admindom.Inventory(cmd.Context(), rt.exec, admindom.InventoryOptions{
				Project:  rt.defaultProject(invProject),
				Env:      invEnv,
				PlayerID: invPlayerID,
				Start:    invStart,
				Count:    invCount,
				Account:  rt.account,
			})
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(data.Items))
			for _, it := range data.Items {
				rows = append(rows, []string{it.ItemID, it.Slug, it.Name, it.Type, strconv.FormatInt(it.Quantity, 10)})
			}
			count := len(data.Items)
			total := data.Total
			return rt.writeOK(res, data, &output.Meta{Count: &count, Total: &total}, &output.TableData{
				Headers: []string{"ITEM_ID", "SLUG", "NAME", "TYPE", "QUANTITY"},
				Rows:    rows,
			})
		},
	}
	invCmd.Flags().StringVar(&invProject, "project", "", "项目名或数字 ID")
	invCmd.Flags().StringVar(&invEnv, "env", "", "环境 ID 或环境名")
	invCmd.Flags().StringVar(&invPlayerID, "player-id", "", "玩家 ID")
	invCmd.Flags().IntVar(&invStart, "start", 0, "分页偏移")
	invCmd.Flags().IntVar(&invCount, "count", 50, "每页数量")

	// admin +grant
	var (
		grantProject      string
		grantEnv          string
		grantPlayerID     string
		grantItemSlug     string
		grantQuantity     int64
		grantItemsRaw     []string
		grantReason       string
		grantDryRun       bool
		grantConfirmToken string
	)
	grantCmd := &cobra.Command{
		Use:   "+grant",
		Short: "向测试服玩家发放指定道具并自动读回验证背包变化（仅限非生产测试服，须预览确认）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			items, err := parseGrantItemFlags(grantItemSlug, grantQuantity, grantItemsRaw)
			if err != nil && strings.TrimSpace(grantConfirmToken) == "" {
				return err
			}
			res, data, err := admindom.Grant(cmd.Context(), rt.exec, admindom.GrantOptions{
				Project:      rt.defaultProject(grantProject),
				Env:          grantEnv,
				PlayerID:     grantPlayerID,
				Items:        items,
				Reason:       grantReason,
				DryRun:       grantDryRun,
				ConfirmToken: grantConfirmToken,
				Account:      rt.account,
			})
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(data.Verification))
			for _, v := range data.Verification {
				afterStr := "(未读回)"
				if v.VerifiedAfter != nil {
					afterStr = strconv.FormatInt(*v.VerifiedAfter, 10)
				}
				rows = append(rows, []string{v.Slug, strconv.FormatInt(v.RequestedQty, 10), afterStr})
			}
			return rt.writeOK(res, data, nil, &output.TableData{
				Headers: []string{"SLUG", "GRANTED_QTY", "VERIFIED_AFTER"},
				Rows:    rows,
			})
		},
	}
	grantCmd.Flags().StringVar(&grantProject, "project", "", "项目名或数字 ID")
	grantCmd.Flags().StringVar(&grantEnv, "env", "", "测试服环境 ID 或名称（生产环境硬拒绝）")
	grantCmd.Flags().StringVar(&grantPlayerID, "player-id", "", "测试服玩家 ID")
	grantCmd.Flags().StringVar(&grantItemSlug, "item", "", "单个道具 slug（配合 --quantity）")
	grantCmd.Flags().Int64Var(&grantQuantity, "quantity", 0, "发放数量（配合 --item）")
	grantCmd.Flags().StringArrayVar(&grantItemsRaw, "grant-item", nil, "批量发放项，格式 slug=quantity（可重复，最多 50 项）")
	grantCmd.Flags().StringVar(&grantReason, "reason", "", "审计原因（必填）")
	grantCmd.Flags().BoolVar(&grantDryRun, "dry-run", false, "仅预览发前背包并签发短期 confirmToken（exit 10）")
	grantCmd.Flags().StringVar(&grantConfirmToken, "confirm", "", "使用 --dry-run 签发的 confirmToken 确认执行")

	cmd.AddCommand(envsCmd, psCmd, invCmd, grantCmd)
	return cmd
}

func parseGrantItemFlags(singleSlug string, singleQty int64, pairs []string) ([]admindom.GrantItemSpec, error) {
	var out []admindom.GrantItemSpec
	if strings.TrimSpace(singleSlug) != "" || singleQty != 0 {
		out = append(out, admindom.GrantItemSpec{Slug: strings.TrimSpace(singleSlug), Quantity: singleQty})
	}
	for _, p := range pairs {
		slug, qtyStr, ok := strings.Cut(p, "=")
		if !ok {
			return nil, output.NewError(output.ExitValidation, "validation", "invalid_grant_item",
				fmt.Sprintf("--grant-item 参数 %q 必须为 slug=quantity 格式", p), "")
		}
		qty, err := strconv.ParseInt(strings.TrimSpace(qtyStr), 10, 64)
		if err != nil {
			return nil, output.NewError(output.ExitValidation, "validation", "invalid_quantity",
				fmt.Sprintf("--grant-item %q 的数量不是有效整数", p), "")
		}
		out = append(out, admindom.GrantItemSpec{Slug: strings.TrimSpace(slug), Quantity: qty})
	}
	return out, nil
}
