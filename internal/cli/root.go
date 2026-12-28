package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/peroperogames/perohub-cli/internal/auth"
	"github.com/peroperogames/perohub-cli/internal/catalog"
	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// Version 在构建时通过 -ldflags 注入（未注入时回退为 dev）。
var Version = "dev"

// Deps 允许在单元测试与契约测试中注入自定义 IO、HTTPClient 与浏览器打开钩子。
type Deps struct {
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	HTTPClient  *http.Client
	DownloadHTTP *http.Client
	OpenBrowser func(url string) error
}

// GlobalFlags 挂载在根命令的持久化参数。
type GlobalFlags struct {
	Profile       string
	Account       string
	ConfigDir     string
	CredentialDir string
	FormatRaw     string
}

type appRuntime struct {
	deps         Deps
	flags        *GlobalFlags
	format       output.Format
	configDir    string
	credDir      string
	cfg          *config.Config
	ctxState     *config.ContextState
	profileName  string
	account      string
	registry     *catalog.Registry
	authMgr      *auth.Manager
	confirmStore *executor.ConfirmStore
	exec         *executor.Executor
}

// Execute 是二进制主入口，返回严格契约退出码（0/1/2/3/4/10）。
func Execute(ctx context.Context) int {
	return ExecuteWithDeps(ctx, os.Args[1:], Deps{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	})
}

// ExecuteWithDeps 执行命令并返回结构化退出码（供进程内契约测试直接调用）。
func ExecuteWithDeps(ctx context.Context, args []string, deps Deps) int {
	if deps.Stdin == nil {
		deps.Stdin = os.Stdin
	}
	if deps.Stdout == nil {
		deps.Stdout = os.Stdout
	}
	if deps.Stderr == nil {
		deps.Stderr = os.Stderr
	}
	var flags GlobalFlags
	cmd := NewRootCmd(deps, &flags)
	cmd.SetArgs(args)
	cmd.SetIn(deps.Stdin)
	cmd.SetOut(deps.Stdout)
	cmd.SetErr(deps.Stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	err := cmd.ExecuteContext(ctx)
	if err == nil {
		return output.ExitOK
	}
	format, fErr := output.ParseFormat(flags.FormatRaw)
	if fErr != nil {
		format = output.FormatJSON
	}
	profileName := flags.Profile
	if profileName == "" {
		profileName = os.Getenv(config.EnvProfile)
	}
	return output.WriteError(deps.Stderr, format, err, profileName, "")
}

// NewRootCmd 构建完整的 perohub-cli 命令树。
func NewRootCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	root := &cobra.Command{
		Use:     "perohub-cli",
		Short:   "Perohub 命令行工具（面向 AI Agent 与策划/美术/运营同事）",
		Version: Version,
		Long: "Perohub 官方命令行客户端：统一覆盖新 Perohub 底座、运营后台（Admin）以及旧服务 CreateHub 与 Task。\n" +
			"默认输出结构化 JSON（--format json），支持独立 CLI OAuth 会话、共享宿主机多账号隔离与安全预览确认门禁（exit 10）。",
	}

	pf := root.PersistentFlags()
	pf.StringVar(&flags.Profile, "profile", "", "Perohub 环境 Profile（prod / test / local，或环境变量 PEROHUB_PROFILE）")
	pf.StringVar(&flags.Account, "account", "", "显式指定账号或 userId（共享宿主机多账号时必填，或环境变量 PEROHUB_ACCOUNT）")
	pf.StringVar(&flags.ConfigDir, "config-dir", "", "自定义配置目录（或环境变量 PEROHUB_CONFIG_DIR）")
	pf.StringVar(&flags.CredentialDir, "credential-dir", "", "自定义凭据目录，用于多人共享宿主机隔离（或环境变量 PEROHUB_CREDENTIAL_DIR）")
	pf.StringVar(&flags.FormatRaw, "format", "json", "输出格式：json（默认）| table | plain")

	root.AddCommand(
		newAuthCmd(deps, flags),
		newWhoamiCmd(deps, flags),
		newConfigCmd(deps, flags),
		newContextCmd(deps, flags),
		newInspectCmd(deps, flags),
		newSchemaCmd(deps, flags),
		newAPICmd(deps, flags),
		newSkillsCmd(deps, flags),
		newHostCmd(deps, flags),
		newAssetsCmd(deps, flags),
		newTaskCmd(deps, flags),
		newAdminCmd(deps, flags),
		newDataCmd(deps, flags),
		newPartnerCmd(deps, flags),
		newMusicCmd(deps, flags),
		newHRCmd(deps, flags),
		newFinanceCmd(deps, flags),
	)
	return root
}

func loadRuntime(deps Deps, flags *GlobalFlags) (*appRuntime, error) {
	format, err := output.ParseFormat(flags.FormatRaw)
	if err != nil {
		return nil, err
	}
	cfgDir, err := config.ResolveConfigDir(flags.ConfigDir)
	if err != nil {
		return nil, err
	}
	credDir, err := config.ResolveCredentialDir(cfgDir, flags.CredentialDir)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(cfgDir)
	if err != nil {
		return nil, err
	}
	ctxState, err := config.LoadContext(cfgDir)
	if err != nil {
		return nil, err
	}

	profileName := strings.TrimSpace(flags.Profile)
	if profileName == "" {
		profileName = strings.TrimSpace(os.Getenv(config.EnvProfile))
	}
	if profileName == "" {
		profileName = strings.TrimSpace(ctxState.Profile)
	}
	if profileName == "" {
		profileName = config.DefaultProfileName
	}

	account := strings.TrimSpace(flags.Account)
	if account == "" {
		account = strings.TrimSpace(os.Getenv(config.EnvAccount))
	}
	if account == "" {
		account = strings.TrimSpace(ctxState.Account)
	}

	reg, err := catalog.DefaultRegistry()
	if err != nil {
		return nil, err
	}
	store := auth.NewCredentialStore(credDir)
	authMgr := auth.NewManager(store, deps.HTTPClient)
	confirmStore := executor.NewConfirmStore(cfgDir)
	exec := executor.New(cfg, profileName, reg, authMgr, confirmStore, deps.HTTPClient)

	return &appRuntime{
		deps:         deps,
		flags:        flags,
		format:       format,
		configDir:    cfgDir,
		credDir:      credDir,
		cfg:          cfg,
		ctxState:     ctxState,
		profileName:  profileName,
		account:      account,
		registry:     reg,
		authMgr:      authMgr,
		confirmStore: confirmStore,
		exec:         exec,
	}, nil
}

func (r *appRuntime) defaultProject(flagVal string) string {
	if strings.TrimSpace(flagVal) != "" {
		return strings.TrimSpace(flagVal)
	}
	return strings.TrimSpace(r.ctxState.DefaultProject)
}

func (r *appRuntime) writeOK(res *executor.Result, data any, meta *output.Meta, table *output.TableData) error {
	env := output.SuccessEnvelope{
		OK:      true,
		Profile: r.profileName,
		Data:    data,
		Meta:    meta,
	}
	if res != nil {
		if res.Profile != "" {
			env.Profile = res.Profile
		}
		env.ServiceTarget = res.ServiceTarget
		if res.User.UserID != "" {
			u := res.User
			env.User = &u
		}
		env.Warnings = res.Warnings
	}
	return output.WriteSuccess(r.deps.Stdout, r.format, env, table)
}

func readJSONInput(raw string, stdin io.Reader) (map[string]any, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	var payload []byte
	var err error
	switch {
	case s == "@-":
		payload, err = io.ReadAll(io.LimitReader(stdin, 4*1024*1024))
		if err != nil {
			return nil, err
		}
	case strings.HasPrefix(s, "@"):
		payload, err = os.ReadFile(strings.TrimPrefix(s, "@"))
		if err != nil {
			return nil, output.NewError(output.ExitValidation, "validation", "read_data_file_failed",
				"无法读取 --data 指定的文件: "+err.Error(), "")
		}
	default:
		payload = []byte(s)
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_json_data",
			"请求体 JSON 解析失败: "+err.Error(), "")
	}
	if m == nil {
		return nil, errors.New("请求体必须为 JSON 对象")
	}
	return m, nil
}
