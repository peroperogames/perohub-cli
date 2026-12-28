package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/peroperogames/perohub-cli/internal/config"
	hostdom "github.com/peroperogames/perohub-cli/internal/domains/host"
	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
	"github.com/peroperogames/perohub-cli/internal/skills"
)

func newConfigCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "查看、安全静态发现与固定 Perohub 服务端点配置",
	}

	var (
		pin        bool
		hostOrigin string
	)
	discoverCmd := &cobra.Command{
		Use:   "discover",
		Short: "安全静态读取 /api/auth/config 与各模块 env.js，检测地址漂移（绝不执行远端 JS）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			existing, ok := rt.cfg.Profiles[rt.profileName]
			if !ok {
				if strings.TrimSpace(hostOrigin) == "" {
					return output.NewError(output.ExitValidation, "validation", "unknown_profile",
						fmt.Sprintf("Profile %q 不存在，请先传入 --host-origin", rt.profileName), "")
				}
				existing = config.Profile{Name: rt.profileName, HostWebOrigin: hostOrigin, ServiceBases: map[string]string{}}
			} else if strings.TrimSpace(hostOrigin) != "" {
				existing.HostWebOrigin = hostOrigin
			}

			disc, err := config.Discover(cmd.Context(), deps.HTTPClient, existing)
			if err != nil {
				return err
			}
			if pin {
				disc.Profile.Pinned = true
				disc.Profile.PinnedAt = time.Now().UTC().Format(time.RFC3339)
				rt.cfg.Profiles[rt.profileName] = disc.Profile
				if err := config.Save(rt.configDir, rt.cfg); err != nil {
					return err
				}
				disc.Pinned = true
			} else if len(disc.Changes) > 0 {
				// 检测到地址漂移且未传 --pin：标记该 Profile 为未固定，阻止在未确认前向新地址发凭据！
				existing.Pinned = false
				rt.cfg.Profiles[rt.profileName] = existing
				_ = config.Save(rt.configDir, rt.cfg)
				disc.Warnings = append(disc.Warnings, output.Warning{
					Code:    "endpoint_drift_detected",
					Message: fmt.Sprintf("检测到 %d 处服务端点漂移，已暂停向该 Profile 发送凭据，请人工核对变更后追加 --pin 确认", len(disc.Changes)),
				})
			}
			env := output.SuccessEnvelope{
				OK:       true,
				Profile:  rt.profileName,
				Data:     disc,
				Warnings: disc.Warnings,
			}
			return output.WriteSuccess(deps.Stdout, rt.format, env, nil)
		},
	}
	discoverCmd.Flags().BoolVar(&pin, "pin", false, "确认发现的地址可信并写入本地 pinned 配置")
	discoverCmd.Flags().StringVar(&hostOrigin, "host-origin", "", "覆盖探测的宿主 Origin（例如 https://test-perohub.peropero.net）")

	showCmd := &cobra.Command{
		Use:   "show",
		Short: "展示当前配置与各模块真实服务基地址",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			warns := append(
				rt.cfg.ColocationWarnings(profile.Name, config.TargetLegacyTask),
				rt.cfg.ColocationWarnings(profile.Name, config.TargetLegacyCreateHub)...,
			)
			env := output.SuccessEnvelope{
				OK:       true,
				Profile:  profile.Name,
				Data:     map[string]any{"configDir": rt.configDir, "profile": profile, "context": rt.ctxState},
				Warnings: warns,
			}
			return output.WriteSuccess(deps.Stdout, rt.format, env, nil)
		},
	}

	var (
		cliRedirectURI string
		remoteCB       string
	)
	pinCmd := &cobra.Command{
		Use:   "pin",
		Short: "手动确认固定当前 Profile（并可选设置本机回环或远程静态回执页回调地址）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			p, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			if strings.TrimSpace(cliRedirectURI) != "" {
				p.CLIRedirectURI = strings.TrimSpace(cliRedirectURI)
			}
			if strings.TrimSpace(remoteCB) != "" {
				p.RemoteCallbackURL = strings.TrimSpace(remoteCB)
			}
			p.Pinned = true
			p.PinnedAt = time.Now().UTC().Format(time.RFC3339)
			rt.cfg.Profiles[p.Name] = p
			if err := config.Save(rt.configDir, rt.cfg); err != nil {
				return err
			}
			return rt.writeOK(nil, map[string]any{"pinned": true, "profile": p}, nil, nil)
		},
	}
	pinCmd.Flags().StringVar(&cliRedirectURI, "cli-redirect-uri", "", "可选：写入飞书白名单已登记的本机回环回调 URL（例如 http://127.0.0.1:18923/callback）")
	pinCmd.Flags().StringVar(&remoteCB, "remote-callback-url", "", "可选：写入飞书白名单已登记的独立静态回执页 URL（默认 <hostOrigin>/cli-auth/callback）")

	cmd.AddCommand(discoverCmd, showCmd, pinCmd)
	return cmd
}

func newContextCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "context",
		Short: "设置或查看默认工作上下文（默认项目、默认 Profile、默认账号）",
	}

	var (
		proj    string
		prof    string
		acct    string
		clearIt bool
	)
	useCmd := &cobra.Command{
		Use:   "use",
		Short: "保存当前默认项目、Profile 或账号，减少重复输入",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			st := rt.ctxState
			if clearIt {
				st = &config.ContextState{}
			} else {
				if strings.TrimSpace(proj) != "" {
					st.DefaultProject = strings.TrimSpace(proj)
				}
				if strings.TrimSpace(prof) != "" {
					st.Profile = strings.TrimSpace(prof)
				}
				if strings.TrimSpace(acct) != "" {
					st.Account = strings.TrimSpace(acct)
				}
			}
			if err := config.SaveContext(rt.configDir, st); err != nil {
				return err
			}
			return rt.writeOK(nil, st, nil, nil)
		},
	}
	useCmd.Flags().StringVar(&proj, "project", "", "默认项目名或项目 ID")
	useCmd.Flags().StringVar(&prof, "set-profile", "", "默认 Profile（prod / test / local）")
	useCmd.Flags().StringVar(&acct, "set-account", "", "默认账号或 userId")
	useCmd.Flags().BoolVar(&clearIt, "clear", false, "清空所有默认上下文")

	showCmd := &cobra.Command{
		Use:   "show",
		Short: "显示当前保存的默认上下文",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			return rt.writeOK(nil, rt.ctxState, nil, nil)
		},
	}

	cmd.AddCommand(useCmd, showCmd)
	return cmd
}

func newInspectCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var rawURL string
	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "解析任意 Perohub 网页链接，识别模块、项目、目录/文件/任务 ID 与推荐命令",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			if strings.TrimSpace(rawURL) == "" && len(args) > 0 {
				rawURL = args[0]
			}
			res, err := resolver.InspectURL(rawURL)
			if err != nil {
				return err
			}
			return rt.writeOK(nil, res, nil, nil)
		},
	}
	cmd.Flags().StringVar(&rawURL, "url", "", "Perohub 网页链接")
	return cmd
}

func newSchemaCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var domain string
	cmd := &cobra.Command{
		Use:   "schema [operationId]",
		Short: "自省已登记操作的精确参数 Schema、权限要求、幂等模式与风险等级",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
				spec, err := rt.registry.Get(args[0])
				if err != nil {
					return err
				}
				return rt.writeOK(nil, spec, nil, nil)
			}
			ops := rt.registry.List(domain)
			rows := make([][]string, 0, len(ops))
			for _, op := range ops {
				blocked := ""
				if op.BlockedInV1 {
					blocked = "blocked-v1"
				}
				rows = append(rows, []string{op.ID, op.Method, string(op.Kind), string(op.RiskTier), blocked, op.Summary})
			}
			count := len(ops)
			return rt.writeOK(nil, map[string]any{"operations": ops}, &output.Meta{Count: &count}, &output.TableData{
				Headers: []string{"OPERATION_ID", "METHOD", "KIND", "RISK_TIER", "STATUS", "SUMMARY"},
				Rows:    rows,
			})
		},
	}
	cmd.Flags().StringVar(&domain, "domain", "", "按业务域过滤（host / assets / task / admin / partner）")
	return cmd
}

func newAPICmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var (
		paramsRaw    []string
		queriesRaw   []string
		formsRaw     []string
		filesRaw     []string
		dataRaw      string
		dryRun       bool
		confirmToken string
	)
	cmd := &cobra.Command{
		Use:   "api <operationId>",
		Short: "调用安全注册表中已登记的原子操作（支持 JSON 与 multipart 上传，禁止任意路径裸调，全量受风险门禁保护）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			opID := strings.TrimSpace(args[0])
			// 明确拒绝类似 GET /v1/... 的任意路径裸调尝试
			if strings.HasPrefix(opID, "/") || strings.Contains(opID, "://") {
				return output.NewError(output.ExitValidation, "validation", "raw_path_forbidden",
					fmt.Sprintf("禁止通过 api 命令发起任意路径裸调 %q", opID),
					"请使用已登记的 operationId（运行 perohub-cli schema 查看全部已登记操作）")
			}

			pathParams, err := parseKeyValuePairs(paramsRaw)
			if err != nil {
				return err
			}
			queryParams, err := parseMultiValuePairs(queriesRaw)
			if err != nil {
				return err
			}
			formFields, err := parseKeyValuePairs(formsRaw)
			if err != nil {
				return err
			}
			formFiles, err := parseKeyValuePairs(filesRaw)
			if err != nil {
				return err
			}
			body, err := readJSONInput(dataRaw, deps.Stdin)
			if err != nil {
				return err
			}

			// 若仅传 --confirm <token>，自动恢复预览阶段锁定的全部参数与文件绑定（校验签名、TTL、文件哈希未篡改）
			if strings.TrimSpace(confirmToken) != "" && !dryRun &&
				len(pathParams) == 0 && len(queryParams) == 0 && body == nil && len(formFields) == 0 && len(formFiles) == 0 {
				stored, sErr := rt.confirmStore.LoadAndVerify(confirmToken)
				if sErr != nil {
					return sErr
				}
				if stored.OperationID != opID {
					return output.NewError(output.ExitValidation, "validation", "confirm_operation_mismatch",
						fmt.Sprintf("确认凭据绑定的是操作 %q，不能用于 %q", stored.OperationID, opID), "")
				}
				pathParams = stored.PathParams
				queryParams = stored.QueryParams
				body = stored.Body
				formFields = stored.FormFields
				formFiles = stored.FormFiles
			}

			res, err := rt.exec.Invoke(cmd.Context(), executor.Request{
				OperationID:  opID,
				PathParams:   pathParams,
				QueryParams:  queryParams,
				Body:         body,
				FormFields:   formFields,
				FormFiles:    formFiles,
				Account:      rt.account,
				DryRun:       dryRun,
				ConfirmToken: confirmToken,
			})
			if err != nil {
				return err
			}
			var decoded any
			if err := json.Unmarshal(res.Data, &decoded); err != nil {
				decoded = string(res.Data)
			}
			return rt.writeOK(res, decoded, nil, nil)
		},
	}
	cmd.Flags().StringArrayVar(&paramsRaw, "param", nil, "路径参数，格式 key=value（可重复）")
	cmd.Flags().StringArrayVar(&queriesRaw, "query", nil, "查询参数，格式 key=value（可重复）")
	cmd.Flags().StringArrayVar(&formsRaw, "form", nil, "multipart/form-data 文本字段，格式 key=value（可重复）")
	cmd.Flags().StringArrayVar(&filesRaw, "file", nil, "multipart/form-data 文件字段，格式 field=/path/to/file（可重复）")
	cmd.Flags().StringVar(&dataRaw, "data", "", "JSON 请求体（支持内联 JSON、@file 或 @- 从 stdin 读取）")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "仅预览请求或生成确认凭据，不执行写入")
	cmd.Flags().StringVar(&confirmToken, "confirm", "", "由 --dry-run 生成的绑定确认凭据")
	return cmd
}

func newSkillsCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "同步内置的 perohub-* Agent Skills（不覆盖外部技能）",
	}
	var (
		dir    string
		dryRun bool
	)
	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "将首批 5 个 perohub-* Skills 安装或更新到目标目录（默认 ~/.agents/skills）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, err := skills.Sync(dir, dryRun)
			if err != nil {
				return err
			}
			return rt.writeOK(nil, res, nil, nil)
		},
	}
	syncCmd.Flags().StringVar(&dir, "dir", "", "目标技能目录（默认 ~/.agents/skills）")
	syncCmd.Flags().BoolVar(&dryRun, "dry-run", false, "仅预览同步变更，不写入磁盘")
	cmd.AddCommand(syncCmd)
	return cmd
}

func newHostCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "host",
		Short: "Perohub 底座通用查询（项目列表、通讯录找人、模块实时权限）",
	}

	var moduleID string
	projCmd := &cobra.Command{
		Use:   "+projects",
		Short: "列出当前用户在指定模块下可进入的项目",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, list, err := hostdom.Projects(cmd.Context(), rt.exec, moduleID, rt.account)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(list))
			for _, p := range list {
				rows = append(rows, []string{p.ID, p.Name})
			}
			count := len(list)
			return rt.writeOK(res, map[string]any{"module": moduleID, "projects": list}, &output.Meta{Count: &count}, &output.TableData{
				Headers: []string{"PROJECT_ID", "NAME"},
				Rows:    rows,
			})
		},
	}
	projCmd.Flags().StringVar(&moduleID, "module", "createhub", "模块 ID（createhub / task / admin / data）")

	var query string
	membersCmd := &cobra.Command{
		Use:   "+members",
		Short: "按姓名或关键词检索活跃成员并获取 Perohub 统一十进制 userId",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, users, hasMore, err := hostdom.SearchMembers(cmd.Context(), rt.exec, query, rt.account)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(users))
			for _, u := range users {
				dept := ""
				if u.Department != nil {
					dept = *u.Department
				}
				rows = append(rows, []string{u.UserID, u.DisplayName, dept})
			}
			count := len(users)
			return rt.writeOK(res, map[string]any{"users": users, "hasMore": hasMore}, &output.Meta{Count: &count, HasMore: &hasMore}, &output.TableData{
				Headers: []string{"USER_ID", "DISPLAY_NAME", "DEPARTMENT"},
				Rows:    rows,
			})
		},
	}
	membersCmd.Flags().StringVar(&query, "query", "", "姓名或关键词")

	var (
		permModule  string
		permProject string
	)
	permCmd := &cobra.Command{
		Use:   "+permissions",
		Short: "查询当前用户在仓内模块（项目级或平台级）下的实时权限点",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := hostdom.ModulePermissions(cmd.Context(), rt.exec, permModule, permProject, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	permCmd.Flags().StringVar(&permModule, "module", "admin", "仓内模块 ID（admin / data / hr / finance / resource）")
	permCmd.Flags().StringVar(&permProject, "project", "", "可选：项目名或项目 ID（省略则查平台级权限）")

	var larkURL string
	larkMetaCmd := &cobra.Command{
		Use:   "+lark-meta",
		Short: "查询飞书文档或网页链接的标题与对象类型",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := hostdom.LarkMeta(cmd.Context(), rt.exec, larkURL, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
	larkMetaCmd.Flags().StringVar(&larkURL, "url", "", "飞书文档或网页 URL")

	cmd.AddCommand(projCmd, membersCmd, permCmd, larkMetaCmd)
	return cmd
}

func parseKeyValuePairs(items []string) (map[string]string, error) {
	out := map[string]string{}
	for _, it := range items {
		k, v, ok := strings.Cut(it, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, output.NewError(output.ExitValidation, "validation", "invalid_param",
				fmt.Sprintf("参数 %q 必须为 key=value 格式", it), "")
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

func parseMultiValuePairs(items []string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, it := range items {
		k, v, ok := strings.Cut(it, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, output.NewError(output.ExitValidation, "validation", "invalid_query_param",
				fmt.Sprintf("查询参数 %q 必须为 key=value 格式", it), "")
		}
		key := strings.TrimSpace(k)
		out[key] = append(out[key], strings.TrimSpace(v))
	}
	return out, nil
}
