package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/output"
)

const (
	EnvConfigDir     = "PEROHUB_CONFIG_DIR"
	EnvCredentialDir = "PEROHUB_CREDENTIAL_DIR"
	EnvProfile       = "PEROHUB_PROFILE"
	EnvAccount       = "PEROHUB_ACCOUNT"

	DefaultProfileName = "prod"

	DefaultProdHostOrigin = "https://perohub.peropero.net"
	DefaultTestHostOrigin = "https://test-perohub.peropero.net"
	DefaultFeishuAppID    = "cli_a3d1f4db45fa500e"
	DefaultFeishuAuthURL  = "https://accounts.feishu.cn/open-apis/authen/v1/authorize"
	DefaultLoopbackPort   = 18923
)

// ServiceTarget 标识路由目标键。
type ServiceTarget string

const (
	TargetHost            ServiceTarget = "host"
	TargetAdmin           ServiceTarget = "admin"
	TargetData            ServiceTarget = "data"
	TargetHR              ServiceTarget = "hr"
	TargetFinance         ServiceTarget = "finance"
	TargetResource        ServiceTarget = "resource"
	TargetLegacyCreateHub ServiceTarget = "legacy-createhub"
	TargetLegacyTask      ServiceTarget = "legacy-task"
	TargetLegacyPartner   ServiceTarget = "legacy-partner"
	TargetLegacyPersonal  ServiceTarget = "legacy-personal"
	TargetLegacyMusic     ServiceTarget = "legacy-music"
)

// Profile 保存某一 Perohub 宿主环境及其已固定（pinned）的各模块服务地址。
type Profile struct {
	Name                   string            `json:"name"`
	HostWebOrigin          string            `json:"hostWebOrigin"`
	PeroUserURL            string            `json:"peroUserUrl"`
	FeishuAppID            string            `json:"feishuAppId"`
	FeishuAuthorizationURL string            `json:"feishuAuthorizationUrl"`
	CLIRedirectURI         string            `json:"cliRedirectUri,omitempty"`
	RemoteCallbackURL      string            `json:"remoteCallbackUrl,omitempty"`
	DeployedModules        []string          `json:"deployedModules,omitempty"`
	ServiceBases           map[string]string `json:"serviceBases"`
	AllowedDownloadHosts   []string          `json:"allowedDownloadHosts,omitempty"`
	Pinned                 bool              `json:"pinned"`
	PinnedAt               string            `json:"pinnedAt,omitempty"`
	AllowInsecureHTTP      bool              `json:"allowInsecureHttp,omitempty"`
}

// Config 是持久化在 config.json 中的顶层配置。
type Config struct {
	SchemaVersion int                `json:"schemaVersion"`
	Profiles      map[string]Profile `json:"profiles"`
}

// ContextState 保存在 context.json 中的默认上下文（当前 Profile、默认项目、默认账号）。
type ContextState struct {
	Profile        string `json:"profile,omitempty"`
	Account        string `json:"account,omitempty"`
	DefaultProject string `json:"defaultProject,omitempty"`
	DefaultModule  string `json:"defaultModule,omitempty"`
}

// DefaultConfig 返回已基于 2026-12-28 实测公开配置初始化的默认配置。
// 注意：测试与生产 Task 当前均指向 api.admin.dev.peropero.net，写测试必须另行通过 Target Allowlist Fixture 隔离。
func DefaultConfig() *Config {
	return &Config{
		SchemaVersion: 1,
		Profiles: map[string]Profile{
			"prod": {
				Name:                   "prod",
				HostWebOrigin:          DefaultProdHostOrigin,
				PeroUserURL:            "https://api.admin.dev.peropero.net/user",
				FeishuAppID:            DefaultFeishuAppID,
				FeishuAuthorizationURL: DefaultFeishuAuthURL,
				CLIRedirectURI:         fmt.Sprintf("http://127.0.0.1:%d/callback", DefaultLoopbackPort),
				RemoteCallbackURL:      DefaultProdHostOrigin + "/cli-auth/callback",
				DeployedModules:        []string{"admin", "createhub", "data", "resource", "task"},
				ServiceBases: map[string]string{
					string(TargetLegacyCreateHub): "https://api.admin.peropero.net/services/perohub/api",
					string(TargetLegacyTask):      "https://api.admin.dev.peropero.net/services/perohub/api",
					string(TargetLegacyMusic):     "https://api.admin.peropero.net/services/perohub/api",
				},
				AllowedDownloadHosts: []string{
					"peropero.net",
					"myqcloud.com",
				},
				Pinned: true,
			},
			"test": {
				Name:                   "test",
				HostWebOrigin:          DefaultTestHostOrigin,
				PeroUserURL:            "https://api.admin.dev.peropero.net/user",
				FeishuAppID:            DefaultFeishuAppID,
				FeishuAuthorizationURL: DefaultFeishuAuthURL,
				CLIRedirectURI:         fmt.Sprintf("http://127.0.0.1:%d/callback", DefaultLoopbackPort),
				RemoteCallbackURL:      DefaultTestHostOrigin + "/cli-auth/callback",
				DeployedModules:        []string{"admin", "createhub", "data", "hr", "partner", "personal", "resource", "task"},
				ServiceBases: map[string]string{
					string(TargetLegacyCreateHub): "https://api.admin.dev.peropero.net/services/perohub/api",
					string(TargetLegacyTask):      "https://api.admin.dev.peropero.net/services/perohub/api",
					string(TargetLegacyPartner):   "https://api.admin.dev.peropero.net/services/perohub/api",
					string(TargetLegacyPersonal):  "https://api.admin.dev.peropero.net/services/perohub/api",
					string(TargetLegacyMusic):     "https://api.admin.dev.peropero.net/services/perohub/api",
				},
				AllowedDownloadHosts: []string{
					"peropero.net",
					"myqcloud.com",
				},
				Pinned: true,
			},
			"local": {
				Name:                   "local",
				HostWebOrigin:          "http://127.0.0.1:5173",
				PeroUserURL:            "http://127.0.0.1:8000",
				FeishuAppID:            DefaultFeishuAppID,
				FeishuAuthorizationURL: DefaultFeishuAuthURL,
				CLIRedirectURI:         fmt.Sprintf("http://127.0.0.1:%d/callback", DefaultLoopbackPort),
				RemoteCallbackURL:      "http://127.0.0.1:5173/cli-auth/callback",
				DeployedModules:        []string{"admin", "createhub", "data", "hr", "partner", "personal", "resource", "task"},
				ServiceBases: map[string]string{
					string(TargetLegacyCreateHub): "http://127.0.0.1:8080/api",
					string(TargetLegacyTask):      "http://127.0.0.1:8080/api",
					string(TargetLegacyPartner):   "http://127.0.0.1:8080/api",
					string(TargetLegacyPersonal):  "http://127.0.0.1:8080/api",
					string(TargetLegacyMusic):     "http://127.0.0.1:8080/api",
				},
				AllowedDownloadHosts: []string{
					"127.0.0.1",
					"localhost",
				},
				Pinned:            true,
				AllowInsecureHTTP: true,
			},
		},
	}
}

// ResolveConfigDir 返回配置目录（优先参数，其次 PEROHUB_CONFIG_DIR，最后用户配置目录）。
func ResolveConfigDir(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Abs(override)
	}
	if v := strings.TrimSpace(os.Getenv(EnvConfigDir)); v != "" {
		return filepath.Abs(v)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		home, hErr := os.UserHomeDir()
		if hErr != nil {
			return "", fmt.Errorf("无法确定配置目录: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "perohub-cli"), nil
}

// ResolveCredentialDir 返回凭据存储目录（支持独立凭据空间隔离共享宿主机）。
func ResolveCredentialDir(configDir, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Abs(override)
	}
	if v := strings.TrimSpace(os.Getenv(EnvCredentialDir)); v != "" {
		return filepath.Abs(v)
	}
	return filepath.Join(configDir, "credentials"), nil
}

// Load 读取 config.json，不存在时返回默认配置。
func Load(configDir string) (*Config, error) {
	path := filepath.Join(configDir, "config.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("读取配置失败 %s: %w", path, err)
	}
	cfg := &Config{}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("解析配置失败 %s: %w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	// 合并未覆盖的内置 profile 兜底项
	defaults := DefaultConfig()
	for name, def := range defaults.Profiles {
		if _, exists := cfg.Profiles[name]; !exists {
			cfg.Profiles[name] = def
		}
	}
	return cfg, nil
}

// Save 原子写入 config.json（0600 权限）。
func Save(configDir string, cfg *Config) error {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	cfg.SchemaVersion = 1
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(filepath.Join(configDir, "config.json"), data, 0o600)
}

// LoadContext 读取 context.json。
func LoadContext(configDir string) (*ContextState, error) {
	path := filepath.Join(configDir, "context.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ContextState{}, nil
		}
		return nil, err
	}
	var st ContextState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SaveContext 原子写入 context.json。
func SaveContext(configDir string, st *ContextState) error {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(filepath.Join(configDir, "context.json"), data, 0o600)
}

// ResolveBaseURL 返回指定目标的实际服务基地址。
func (p Profile) ResolveBaseURL(target ServiceTarget) (string, error) {
	switch target {
	case TargetHost, TargetAdmin, TargetData, TargetHR, TargetFinance, TargetResource:
		if err := ValidateServiceURL(p.HostWebOrigin, p.AllowInsecureHTTP); err != nil {
			return "", err
		}
		return strings.TrimRight(p.HostWebOrigin, "/"), nil
	default:
		base := strings.TrimSpace(p.ServiceBases[string(target)])
		if base == "" {
			return "", output.NewError(output.ExitError, "configuration", "service_base_missing",
				fmt.Sprintf("Profile %q 未配置服务目标 %q 的基地址", p.Name, target),
				"请先执行 perohub-cli config discover --profile "+p.Name+" --pin 核对并固定服务地址")
		}
		if err := ValidateServiceURL(base, p.AllowInsecureHTTP); err != nil {
			return "", err
		}
		return strings.TrimRight(base, "/"), nil
	}
}

// IsModuleDeployed 检查模块是否在该 Profile 已部署模块列表中（列表为空时不做客户端阻断）。
func (p Profile) IsModuleDeployed(moduleID string) bool {
	if len(p.DeployedModules) == 0 {
		return true
	}
	for _, m := range p.DeployedModules {
		if m == moduleID {
			return true
		}
	}
	return false
}

// ColocationWarnings 检测当前目标是否与其他环境（特别是 prod）共享同一后端地址，返回明确提示警告。
func (c *Config) ColocationWarnings(profileName string, target ServiceTarget) []output.Warning {
	p, ok := c.Profiles[profileName]
	if !ok {
		return nil
	}
	curBase, err := p.ResolveBaseURL(target)
	if err != nil {
		return nil
	}
	var warns []output.Warning
	for otherName, other := range c.Profiles {
		if otherName == profileName {
			continue
		}
		if otherName != "prod" && profileName != "prod" {
			continue
		}
		otherBase, oErr := other.ResolveBaseURL(target)
		if oErr != nil {
			continue
		}
		if strings.EqualFold(curBase, otherBase) {
			warns = append(warns, output.Warning{
				Code: "shared_endpoint_colocation",
				Message: fmt.Sprintf("当前 Profile %q 的 %s 目标（%s）与 Profile %q 共用同一服务地址，数据可能未按环境隔离",
					profileName, target, curBase, otherName),
				Hint: "切勿仅凭 --profile test 执行写操作或自动化写验收；写验收须通过 Target Allowlist Fixture 锁定隔离夹具",
			})
		}
	}
	return warns
}

// ValidateServiceURL 校验服务基地址合法性：拒绝凭据、查询串、片段以及非本地明文 HTTP。
func ValidateServiceURL(raw string, allowInsecureHTTP bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return output.NewError(output.ExitValidation, "validation", "invalid_url", "服务地址不能为空", "")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return output.NewError(output.ExitValidation, "validation", "invalid_url", fmt.Sprintf("服务地址格式无效: %q", raw), "")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return output.NewError(output.ExitValidation, "validation", "invalid_url",
			fmt.Sprintf("服务地址不得包含凭据、查询参数或片段: %q", raw), "")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	isLoopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if scheme != "https" {
		if !(scheme == "http" && (allowInsecureHTTP || isLoopback)) {
			return output.NewError(output.ExitValidation, "validation", "insecure_url",
				fmt.Sprintf("非本机服务地址必须使用 HTTPS: %q", raw), "")
		}
	}
	return nil
}

// --- 安全静态 config discover（只解析声明，严禁执行远端 JS） ---

var (
	// 严格仅匹配 `export const API_BASE = "https://..."`（允许单双引号与可选分号/空白，绝不执行 JS）。
	reExportAPIBase = regexp.MustCompile(`(?m)^\s*export\s+const\s+API_BASE\s*=\s*(?:"([^"\\\r\n]+)"|'([^'\\\r\n]+)')\s*;?\s*$`)
	reModuleID      = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
)

// ParseEnvJSStatic 以纯静态正则安全提取 env.js 中的 API_BASE，拒绝多语句、可执行脚本或非法的地址。
func ParseEnvJSStatic(content string, allowInsecureHTTP bool) (string, error) {
	if len(content) > 4096 {
		return "", output.NewError(output.ExitError, "security", "env_js_too_large",
			"远端 env.js 超过安全体积限制（4 KiB），拒绝解析", "")
	}
	// 剥离纯空白行与单行注释行后，只允许存在唯一一条 export const API_BASE 声明。
	var significant []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		significant = append(significant, trimmed)
	}
	if len(significant) != 1 {
		return "", output.NewError(output.ExitError, "security", "env_js_unexpected_syntax",
			fmt.Sprintf("远端 env.js 包含非预期脚本内容（有效行数=%d），已拒绝解析", len(significant)),
			"config discover 仅允许静态读取单一 export const API_BASE 声明，绝不执行远端 JavaScript")
	}
	m := reExportAPIBase.FindStringSubmatch(significant[0])
	if len(m) == 0 {
		return "", output.NewError(output.ExitError, "security", "env_js_unexpected_syntax",
			"远端 env.js 不符合 export const API_BASE = \"...\" 静态格式，已拒绝解析", "")
	}
	apiBase := m[1]
	if apiBase == "" {
		apiBase = m[2]
	}
	if err := ValidateServiceURL(apiBase, allowInsecureHTTP); err != nil {
		return "", err
	}
	return strings.TrimRight(apiBase, "/"), nil
}

// AuthConfigResponse 对应底座公开端点 GET /api/auth/config。
type AuthConfigResponse struct {
	AuthDisabled           bool     `json:"auth_disabled"`
	FeishuAppID            string   `json:"feishu_app_id"`
	FeishuAuthorizationURL string   `json:"feishu_authorization_url"`
	FeishuRedirectURI      string   `json:"feishu_redirect_uri"`
	PeroUserURL            string   `json:"pero_user_url"`
	Modules                []string `json:"modules"`
}

// EndpointChange 记录与已 pinned 配置之间的地址漂移。
type EndpointChange struct {
	Field    string `json:"field"`
	Previous string `json:"previous"`
	Current  string `json:"current"`
}

// DiscoverResult 表示一次 config discover 的完整结果与漂移检测结论。
type DiscoverResult struct {
	Profile   Profile          `json:"profile"`
	Changes   []EndpointChange `json:"changes"`
	Pinned    bool             `json:"pinned"`
	Warnings  []output.Warning `json:"warnings,omitempty"`
}

var legacyModuleTargetMap = map[string]ServiceTarget{
	"createhub": TargetLegacyCreateHub,
	"task":      TargetLegacyTask,
	"partner":   TargetLegacyPartner,
	"personal":  TargetLegacyPersonal,
}

// Discover 从 hostWebOrigin 只读发现公开身份配置与各仓外模块 env.js，并对比已 pinned 配置检测漂移。
// 注意：本函数绝不发送任何 Bearer 令牌或 Cookie，也不执行远端 JS。
func Discover(ctx context.Context, client *http.Client, existing Profile) (*DiscoverResult, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	// 禁止跨域自动重定向，防止重定向劫持可信发现来源。
	safeClient := *client
	safeClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if err := ValidateServiceURL(existing.HostWebOrigin, existing.AllowInsecureHTTP); err != nil {
		return nil, err
	}
	origin := strings.TrimRight(existing.HostWebOrigin, "/")
	authCfgURL := origin + "/api/auth/config"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authCfgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := safeClient.Do(req)
	if err != nil {
		return nil, output.NewError(output.ExitError, "network", "discover_failed",
			fmt.Sprintf("请求 %s 失败: %v", authCfgURL, err), "")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, output.NewError(output.ExitError, "upstream", "discover_http_error",
			fmt.Sprintf("请求 %s 返回 HTTP %d", authCfgURL, resp.StatusCode), "")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}
	var authCfg AuthConfigResponse
	if err := json.Unmarshal(body, &authCfg); err != nil {
		return nil, output.NewError(output.ExitError, "upstream", "discover_invalid_json",
			fmt.Sprintf("解析 %s 响应失败: %v", authCfgURL, err), "")
	}
	if authCfg.PeroUserURL != "" {
		if err := ValidateServiceURL(authCfg.PeroUserURL, existing.AllowInsecureHTTP); err != nil {
			return nil, err
		}
	}
	if authCfg.FeishuAuthorizationURL != "" {
		if err := ValidateServiceURL(authCfg.FeishuAuthorizationURL, existing.AllowInsecureHTTP); err != nil {
			return nil, err
		}
	}

	discovered := existing
	discovered.HostWebOrigin = origin
	if authCfg.PeroUserURL != "" {
		discovered.PeroUserURL = strings.TrimRight(authCfg.PeroUserURL, "/")
	}
	if authCfg.FeishuAppID != "" {
		discovered.FeishuAppID = authCfg.FeishuAppID
	}
	if authCfg.FeishuAuthorizationURL != "" {
		discovered.FeishuAuthorizationURL = authCfg.FeishuAuthorizationURL
	}
	var validModules []string
	for _, m := range authCfg.Modules {
		if reModuleID.MatchString(m) {
			validModules = append(validModules, m)
		}
	}
	sort.Strings(validModules)
	discovered.DeployedModules = validModules

	if discovered.ServiceBases == nil {
		discovered.ServiceBases = map[string]string{}
	} else {
		copied := make(map[string]string, len(discovered.ServiceBases))
		for k, v := range discovered.ServiceBases {
			copied[k] = v
		}
		discovered.ServiceBases = copied
	}

	var warns []output.Warning
	for _, mod := range validModules {
		target, isLegacy := legacyModuleTargetMap[mod]
		if !isLegacy {
			continue
		}
		envURL := fmt.Sprintf("%s/_modules/%s/env.js", origin, mod)
		eReq, err := http.NewRequestWithContext(ctx, http.MethodGet, envURL, nil)
		if err != nil {
			return nil, err
		}
		eResp, err := safeClient.Do(eReq)
		if err != nil {
			warns = append(warns, output.Warning{
				Code:    "discover_module_env_failed",
				Message: fmt.Sprintf("读取模块 %s 的 env.js 失败: %v", mod, err),
			})
			continue
		}
		eBody, rErr := io.ReadAll(io.LimitReader(eResp.Body, 8192))
		eResp.Body.Close()
		if rErr != nil || eResp.StatusCode != http.StatusOK {
			warns = append(warns, output.Warning{
				Code:    "discover_module_env_unavailable",
				Message: fmt.Sprintf("模块 %s 的 env.js 不可用（HTTP %d）", mod, eResp.StatusCode),
			})
			continue
		}
		apiBase, pErr := ParseEnvJSStatic(string(eBody), existing.AllowInsecureHTTP)
		if pErr != nil {
			return nil, pErr
		}
		discovered.ServiceBases[string(target)] = apiBase
	}

	changes := DiffPinnedEndpoints(existing, discovered)
	return &DiscoverResult{
		Profile:  discovered,
		Changes:  changes,
		Pinned:   false,
		Warnings: warns,
	}, nil
}

// DiffPinnedEndpoints 对比新旧 Profile 中的关键身份与服务基地址，检测漂移。
func DiffPinnedEndpoints(previous, current Profile) []EndpointChange {
	var changes []EndpointChange
	add := func(field, prev, cur string) {
		if prev != "" && cur != "" && !strings.EqualFold(prev, cur) {
			changes = append(changes, EndpointChange{Field: field, Previous: prev, Current: cur})
		}
	}
	add("hostWebOrigin", previous.HostWebOrigin, current.HostWebOrigin)
	add("peroUserUrl", previous.PeroUserURL, current.PeroUserURL)
	add("feishuAppId", previous.FeishuAppID, current.FeishuAppID)

	keys := map[string]struct{}{}
	for k := range previous.ServiceBases {
		keys[k] = struct{}{}
	}
	for k := range current.ServiceBases {
		keys[k] = struct{}{}
	}
	sortedKeys := make([]string, 0, len(keys))
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)
	for _, k := range sortedKeys {
		add("serviceBases."+k, previous.ServiceBases[k], current.ServiceBases[k])
	}
	return changes
}

// atomicWriteFile 通过同目录临时文件 + fsync + rename 原子落盘。
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
