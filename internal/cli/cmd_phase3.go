package cli

import (
	"github.com/spf13/cobra"

	datadom "github.com/peroperogames/perohub-cli/internal/domains/data"
	musicdom "github.com/peroperogames/perohub-cli/internal/domains/music"
	orgdom "github.com/peroperogames/perohub-cli/internal/domains/org"
	partnerdom "github.com/peroperogames/perohub-cli/internal/domains/partner"
)

func newDataCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "data",
		Short: "Perohub 数据中心只读查询与自然语言问答（面板 / 数据集 / 告警 / 计算任务 / Ask）",
	}

	var (
		panelsProject string
		panelsScope   string
	)
	panelsCmd := &cobra.Command{
		Use:   "+panels",
		Short: "列出项目共享面板或个人面板",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := datadom.Panels(cmd.Context(), rt.exec, rt.defaultProject(panelsProject), panelsScope, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	panelsCmd.Flags().StringVar(&panelsProject, "project", "", "项目名或数字 ID")
	panelsCmd.Flags().StringVar(&panelsScope, "scope", "project", "面板范围：project（默认）| personal")

	var dsProject string
	dsCmd := &cobra.Command{
		Use:   "+datasets",
		Short: "列出项目数据集列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := datadom.Datasets(cmd.Context(), rt.exec, rt.defaultProject(dsProject), rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	dsCmd.Flags().StringVar(&dsProject, "project", "", "项目名或数字 ID")

	var (
		alertsProject  string
		alertsIssues   bool
		alertsState    string
		alertsSeverity string
		alertsLimit    int
	)
	alertsCmd := &cobra.Command{
		Use:   "+alerts",
		Short: "查询数据中心项目告警概览或告警问题列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := datadom.Alerts(cmd.Context(), rt.exec, rt.defaultProject(alertsProject), alertsIssues, alertsState, alertsSeverity, alertsLimit, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	alertsCmd.Flags().StringVar(&alertsProject, "project", "", "项目名或数字 ID")
	alertsCmd.Flags().BoolVar(&alertsIssues, "issues", false, "列出告警明细而非仅概览")
	alertsCmd.Flags().StringVar(&alertsState, "state", "", "按告警状态筛选")
	alertsCmd.Flags().StringVar(&alertsSeverity, "severity", "", "按告警级别筛选")
	alertsCmd.Flags().IntVar(&alertsLimit, "limit", 20, "返回条数")

	var jobsProject string
	jobsCmd := &cobra.Command{
		Use:   "+jobs",
		Short: "查询数据中心项目计算任务概览",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := datadom.JobsOverview(cmd.Context(), rt.exec, rt.defaultProject(jobsProject), rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	jobsCmd.Flags().StringVar(&jobsProject, "project", "", "项目名或数字 ID")

	var (
		askProject  string
		askQuestion string
	)
	askCmd := &cobra.Command{
		Use:   "+ask",
		Short: "向数据中心发起自然语言指标问答（只读语义）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := datadom.Ask(cmd.Context(), rt.exec, rt.defaultProject(askProject), askQuestion, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	askCmd.Flags().StringVar(&askProject, "project", "", "项目名或数字 ID")
	askCmd.Flags().StringVar(&askQuestion, "question", "", "自然语言问题（最多 300 字符）")

	cmd.AddCommand(panelsCmd, dsCmd, alertsCmd, jobsCmd, askCmd)
	return cmd
}

func newPartnerCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "partner",
		Short: "Perohub 拍档通讯录只读查询（名片列表 / 详情 / 清单 / 评论）",
	}

	var (
		listQuery    string
		listType     string
		listCategory string
		listListID   string
		listStarred  bool
		listPage     int
		listPageSize int
	)
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "搜索或筛选拍档名片列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := partnerdom.List(cmd.Context(), rt.exec, partnerdom.ListOptions{
				Query:    listQuery,
				Type:     listType,
				Category: listCategory,
				ListID:   listListID,
				Starred:  listStarred,
				Page:     listPage,
				PageSize: listPageSize,
				Account:  rt.account,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	listCmd.Flags().StringVar(&listQuery, "q", "", "搜索名称或标签")
	listCmd.Flags().StringVar(&listType, "type", "", "名片类型（personal / organization）")
	listCmd.Flags().StringVar(&listCategory, "category", "", "分类（artist / musician / kol / partner / supplier / vendor / media）")
	listCmd.Flags().StringVar(&listListID, "list-id", "", "按清单 ID 筛选")
	listCmd.Flags().BoolVar(&listStarred, "starred", false, "仅查看已星标收藏的拍档")
	listCmd.Flags().IntVar(&listPage, "page", 1, "页码")
	listCmd.Flags().IntVar(&listPageSize, "page-size", 20, "每页数量")

	var getID string
	getCmd := &cobra.Command{
		Use:   "+get",
		Short: "获取单个拍档名片详情",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := partnerdom.Get(cmd.Context(), rt.exec, getID, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	getCmd.Flags().StringVar(&getID, "id", "", "拍档名片 ID")

	listsCmd := &cobra.Command{
		Use:   "+lists",
		Short: "列出当前用户可见的拍档清单",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := partnerdom.Lists(cmd.Context(), rt.exec, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}

	var (
		commID       string
		commPage     int
		commPageSize int
	)
	commentsCmd := &cobra.Command{
		Use:   "+comments",
		Short: "分页查看拍档名片评论",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := partnerdom.Comments(cmd.Context(), rt.exec, commID, commPage, commPageSize, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	commentsCmd.Flags().StringVar(&commID, "id", "", "拍档名片 ID")
	commentsCmd.Flags().IntVar(&commPage, "page", 1, "页码")
	commentsCmd.Flags().IntVar(&commPageSize, "page-size", 20, "每页数量")

	cmd.AddCommand(listCmd, getCmd, listsCmd, commentsCmd)
	return cmd
}

func newMusicCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "music",
		Short: "MusicHub 曲目检索、详情与安全素材拉取（音源 / 封面 / 歌词）",
	}

	var (
		listDirID      int64
		listAll        bool
		listFavorites  bool
		listTodo       int
		listFieldName  string
		listFieldValue string
		listPage       int
		listSize       int
	)
	listCmd := &cobra.Command{
		Use:   "+list",
		Short: "查询 MusicHub 曲目列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := musicdom.List(cmd.Context(), rt.exec, musicdom.ListOptions{
				DirID:      listDirID,
				All:        listAll,
				Favorites:  listFavorites,
				Todo:       listTodo,
				FieldName:  listFieldName,
				FieldValue: listFieldValue,
				Page:       listPage,
				Size:       listSize,
				Account:    rt.account,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	listCmd.Flags().Int64Var(&listDirID, "dir-id", 0, "音乐目录 ID")
	listCmd.Flags().BoolVar(&listAll, "all", false, "查询全部目录")
	listCmd.Flags().BoolVar(&listFavorites, "favorites", false, "仅查看收藏歌曲")
	listCmd.Flags().IntVar(&listTodo, "todo", 0, "待办类型（1=提案，2=商务）")
	listCmd.Flags().StringVar(&listFieldName, "field", "", "搜索字段名")
	listCmd.Flags().StringVar(&listFieldValue, "value", "", "搜索字段值")
	listCmd.Flags().IntVar(&listPage, "page", 1, "页码")
	listCmd.Flags().IntVar(&listSize, "size", 20, "每页数量")

	var infoID string
	infoCmd := &cobra.Command{
		Use:   "+info",
		Short: "获取单首曲目详情",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := musicdom.Info(cmd.Context(), rt.exec, infoID, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	infoCmd.Flags().StringVar(&infoID, "id", "", "曲目 ID")

	var (
		pullID     string
		pullOutDir string
		pullKind   string
		pullForce  bool
		pullDryRun bool
	)
	pullCmd := &cobra.Command{
		Use:   "+pull",
		Short: "安全下载曲目音源、封面或歌词到本地目录（无 Bearer 下载 + SHA-256 manifest）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := musicdom.Pull(cmd.Context(), rt.exec, musicdom.PullOptions{
				MusicID:            pullID,
				OutDir:             pullOutDir,
				Kind:               pullKind,
				Force:              pullForce,
				DryRun:             pullDryRun,
				Account:            rt.account,
				DownloadHTTPClient: deps.DownloadHTTP,
			})
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	pullCmd.Flags().StringVar(&pullID, "id", "", "曲目 ID")
	pullCmd.Flags().StringVar(&pullOutDir, "out", "", "输出根目录")
	pullCmd.Flags().StringVar(&pullKind, "kind", "source", "下载类型：source | cover | lyrics | all")
	pullCmd.Flags().BoolVar(&pullForce, "force", false, "覆盖本地已修改文件")
	pullCmd.Flags().BoolVar(&pullDryRun, "dry-run", false, "仅预览不下载")

	cmd.AddCommand(listCmd, infoCmd, pullCmd)
	return cmd
}

func newHRCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hr",
		Short: "Perohub 人事模块（平台级只读）",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "+directory",
		Short: "查询员工花名册",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := orgdom.HRDirectory(cmd.Context(), rt.exec, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	})
	return cmd
}

func newFinanceCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "finance",
		Short: "Perohub 财务模块（平台级只读）",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "+budgets",
		Short: "查询财务预算列表",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := orgdom.FinanceBudgets(cmd.Context(), rt.exec, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	})
	return cmd
}
