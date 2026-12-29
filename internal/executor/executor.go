package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/peroperogames/perohub-cli/internal/auth"
	"github.com/peroperogames/perohub-cli/internal/catalog"
	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/executor/internal/transport"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// TargetContext 记录操作关联的实时业务环境目标（供 Admin 生产保护与确认凭据绑定）。
type TargetContext struct {
	ProjectID           string
	EnvironmentID       string
	EnvironmentLabel    string
	PosID               string
	Production          bool
	EnvironmentResolved bool
}

// Request 是汇聚到单一执行内核的统一调用请求。
type Request struct {
	OperationID  string
	PathParams   map[string]string
	QueryParams  map[string][]string
	Body         map[string]any
	FormFields   map[string]string
	FormFiles    map[string]string
	Account      string
	DryRun       bool
	ConfirmToken string
	PreviewExtra any
	Target       TargetContext
	// AllowSkipPreview 仅允许低风险写操作（如 CreateHub 下载审计上报）跳过 exit 10。
	IdempotencyKey string
}

// Result 是执行内核返回的统一结果。
type Result struct {
	Operation     catalog.OperationSpec
	Profile       string
	ServiceTarget string
	User          output.UserSummary
	Data          json.RawMessage
	Warnings      []output.Warning
	Outcome       string
	CommandID     string
}

// Executor 是全 CLI 唯一允许发起业务请求的不可绕过执行内核。
// Shortcut (+verb)、原子命令与 `api <operationId>` 全部通过本对象执行。
type Executor struct {
	Config       *config.Config
	ProfileName  string
	Registry     *catalog.Registry
	Auth         *auth.Manager
	ConfirmStore *ConfirmStore
	transport    *transport.Client
}

// New 创建单一执行内核。
func New(cfg *config.Config, profileName string, reg *catalog.Registry, authMgr *auth.Manager, confirmStore *ConfirmStore, httpClient *http.Client) *Executor {
	return &Executor{
		Config:       cfg,
		ProfileName:  profileName,
		Registry:     reg,
		Auth:         authMgr,
		ConfirmStore: confirmStore,
		transport:    transport.NewClient(httpClient),
	}
}

// Profile 返回当前激活的 Profile。
func (e *Executor) Profile() (config.Profile, error) {
	p, ok := e.Config.Profiles[e.ProfileName]
	if !ok {
		return config.Profile{}, output.NewError(output.ExitValidation, "configuration", "unknown_profile",
			fmt.Sprintf("未知 Profile %q", e.ProfileName),
			"请使用 prod、test、local 或已配置的自定义 Profile")
	}
	return p, nil
}

// Invoke 执行固定拦截管线：注册表校验 -> 端点校验 -> 凭据核对/续期 -> 风险门禁 & Preview ConfirmToken -> 传输调用。
func (e *Executor) Invoke(ctx context.Context, req Request) (*Result, error) {
	// 1. 注册表校验（未登记操作直接拒绝）
	spec, err := e.Registry.Get(req.OperationID)
	if err != nil {
		return nil, err
	}
	if err := spec.ValidateInput(req.PathParams, req.QueryParams, req.Body, req.FormFields, req.FormFiles); err != nil {
		return nil, err
	}

	// 2. Profile、部署模块与实际服务基地址校验
	profile, err := e.Profile()
	if err != nil {
		return nil, err
	}
	if !profile.Pinned {
		return nil, output.NewError(output.ExitError, "security", "unpinned_profile",
			fmt.Sprintf("Profile %q 的服务地址尚未确认固定（pinned=false），已停止发送凭据", profile.Name),
			"请先执行 perohub-cli config discover --profile "+profile.Name+" --pin 核对可信服务地址")
	}
	if spec.ModuleID != "" && !profile.IsModuleDeployed(spec.ModuleID) {
		return nil, output.NewError(output.ExitError, "configuration", "module_not_deployed",
			fmt.Sprintf("模块 %q 未列在当前 Profile %q 的已部署目录中（已部署：%v）", spec.ModuleID, profile.Name, profile.DeployedModules),
			"请核对 --profile 或运行 perohub-cli config discover 刷新部署目录")
	}
	baseURL, err := profile.ResolveBaseURL(spec.ServiceTarget)
	if err != nil {
		return nil, err
	}

	// 3. 首版硬封锁检查（先于任何写执行，即使传了 --yes 或 confirmToken 也不放行）
	if spec.BlockedInV1 || spec.RiskTier == catalog.RiskProdBlockedV1 {
		msg := spec.BlockReason
		if msg == "" {
			msg = fmt.Sprintf("操作 %s 在 MVP v1 中已硬关闭", spec.ID)
		}
		hint := "MVP v1 仅开放测试服发道具写入与资产/任务/后台只读能力"
		if spec.Domain == "assets" && spec.RiskTier == catalog.RiskIrreversibleWrite {
			hint = "资源永久删除已在 CLI 硬关闭；如需删除文件或目录请改用可恢复的回收站命令 perohub-cli assets +trash"
		}
		return nil, &output.CLIError{
			ExitCode:      output.ExitPermission,
			Profile:       profile.Name,
			ServiceTarget: baseURL,
			Detail: output.ErrorDetail{
				Type:    "authorization",
				Subtype: "blocked_in_v1",
				Outcome: "refused",
				Message: msg,
				Hint:    hint,
				Action:  spec.ID,
				Risk:    string(spec.RiskTier),
			},
		}
	}

	// 4. 实时环境生产写入硬锁（针对所有运营后台写操作）
	if spec.Kind == catalog.KindWrite && spec.ServiceTarget == config.TargetAdmin {
		if !req.Target.EnvironmentResolved {
			return nil, &output.CLIError{
				ExitCode:      output.ExitPermission,
				Profile:       profile.Name,
				ServiceTarget: baseURL,
				Detail: output.ErrorDetail{
					Type:    "authorization",
					Subtype: "environment_target_unresolved",
					Outcome: "refused",
					Message: fmt.Sprintf("运营后台写操作 %s 必须先实时解析项目环境绑定（production 与 posId）后方可执行", spec.ID),
					Hint:    "请使用 perohub-cli admin +grant 或由调用方先查询 admin.project.environments 核验目标环境",
					Action:  spec.ID,
					Risk:    string(spec.RiskTier),
				},
			}
		}
		if req.Target.Production {
			sub := "prod_write_blocked_v1"
			if spec.TestOnly {
				sub = "test_environment_only"
			}
			return nil, &output.CLIError{
				ExitCode:      output.ExitPermission,
				Profile:       profile.Name,
				ServiceTarget: baseURL,
				Detail: output.ErrorDetail{
					Type:    "authorization",
					Subtype: sub,
					Outcome: "refused",
					Message: fmt.Sprintf("目标环境 %q 为生产环境（production=true），操作 %s 已被硬拒绝（MVP v1 关闭一切生产写入）", req.Target.EnvironmentID, spec.ID),
					Hint:    "请切换到非生产测试服环境；可先运行 perohub-cli admin +envs 查看各环境 production 标识",
					Action:  spec.ID,
					Risk:    string(spec.RiskTier),
				},
			}
		}
		if strings.TrimSpace(req.Target.PosID) == "" {
			return nil, &output.CLIError{
				ExitCode:      output.ExitError,
				Profile:       profile.Name,
				ServiceTarget: baseURL,
				Detail: output.ErrorDetail{
					Type:    "conflict",
					Subtype: "environment_not_bound",
					Outcome: "refused",
					Message: fmt.Sprintf("项目 %s 在环境 %s 中未绑定有效 POS 应用", req.Target.ProjectID, req.Target.EnvironmentID),
					Action:  spec.ID,
					Risk:    string(spec.RiskTier),
				},
			}
		}
	}

	// 5. 获取并安全续期独立 CLI 会话令牌
	cred, err := e.Auth.EnsureValidToken(ctx, profile, req.Account)
	if err != nil {
		return nil, err
	}

	colocWarns := e.Config.ColocationWarnings(profile.Name, spec.ServiceTarget)

	// 6. 高风险/不可逆/测试服写操作 Preview -> ConfirmToken 两阶段门禁
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if spec.RequiresConfirmation() {
		if e.ConfirmStore == nil {
			return nil, output.NewError(output.ExitError, "internal", "confirm_store_missing", "未初始化确认门禁存储", "")
		}
		paramsHash := CanonicalParamsHash(req.PathParams, req.QueryParams, req.Body, req.FormFields, req.FormFiles)
		currentBinding := ConfirmBinding{
			ActorUserID:    cred.UserID,
			Profile:        profile.Name,
			ServiceBaseURL: baseURL,
			ProjectID:      req.Target.ProjectID,
			EnvironmentID:  req.Target.EnvironmentID,
			PosID:          req.Target.PosID,
			Production:     req.Target.Production,
			OperationID:    spec.ID,
			ParamsSHA256:   paramsHash,
			PathParams:     req.PathParams,
			QueryParams:    req.QueryParams,
			Body:           req.Body,
			FormFields:     req.FormFields,
			FormFiles:      req.FormFiles,
		}

		if req.DryRun || strings.TrimSpace(req.ConfirmToken) == "" {
			if spec.IdempotencyMode == catalog.IdempotencyUUID && idempotencyKey == "" {
				idempotencyKey = uuid.NewString()
			}
			currentBinding.CommandID = idempotencyKey
			token, issued, iErr := e.ConfirmStore.Issue(currentBinding)
			if iErr != nil {
				return nil, iErr
			}
			previewPayload := map[string]any{
				"operationId":    spec.ID,
				"riskTier":       spec.RiskTier,
				"profile":        profile.Name,
				"serviceBaseUrl": baseURL,
				"actorUserId":    cred.UserID,
				"projectId":      req.Target.ProjectID,
				"environmentId":  req.Target.EnvironmentID,
				"environment":    req.Target.EnvironmentLabel,
				"posId":          req.Target.PosID,
				"production":     req.Target.Production,
				"commandId":      issued.CommandID,
				"expiresAt":      issued.ExpiresAt,
				"pathParams":     req.PathParams,
				"body":           req.Body,
				"formFields":     req.FormFields,
				"formFiles":      req.FormFiles,
			}
			if req.PreviewExtra != nil {
				previewPayload["snapshot"] = req.PreviewExtra
			}
			return nil, &output.CLIError{
				ExitCode:      output.ExitConfirmation,
				Profile:       profile.Name,
				ServiceTarget: baseURL,
				Warnings:      colocWarns,
				Detail: output.ErrorDetail{
					Type:         "confirmation",
					Subtype:      "confirmation_required",
					Outcome:      "refused",
					CommandID:    issued.CommandID,
					Message:      fmt.Sprintf("写操作 %s 需要用户显式确认（exit 10）；已生成绑定当前目标与参数的短期确认凭据", spec.ID),
					Hint:         fmt.Sprintf("请向用户展示 preview 详情并获明确同意后，使用 --confirm %s 执行（5 分钟内有效，目标或参数变更自动作废）", token),
					Action:       spec.ID,
					Risk:         string(spec.RiskTier),
					ConfirmToken: token,
					Preview:      previewPayload,
				},
			}
		}

		// 确认执行：核验签名、TTL、未消费以及实时目标/参数未漂移
		stored, vErr := e.ConfirmStore.LoadAndVerify(req.ConfirmToken)
		if vErr != nil {
			return nil, vErr
		}
		if err := e.ConfirmStore.VerifyMatchesCurrent(stored, currentBinding); err != nil {
			return nil, err
		}
		// 锁定预览阶段生成的原始 commandId，禁止换新 UUID！
		if stored.CommandID != "" {
			idempotencyKey = stored.CommandID
		}
		// 先消费确认凭据再发远端请求，防止并发重放
		if err := e.ConfirmStore.MarkConsumed(stored.TokenID); err != nil {
			return nil, err
		}
	} else if req.DryRun {
		// 低风险写或只读操作传了 --dry-run 时直接返回请求预览而不发远端写请求
		previewData, _ := json.Marshal(map[string]any{
			"dryRun":         true,
			"operationId":    spec.ID,
			"method":         spec.Method,
			"pathTemplate":   spec.PathTemplate,
			"serviceBaseUrl": baseURL,
			"pathParams":     req.PathParams,
			"queryParams":    req.QueryParams,
			"body":           req.Body,
		})
		return &Result{
			Operation:     spec,
			Profile:       profile.Name,
			ServiceTarget: baseURL,
			User:          output.UserSummary{UserID: cred.UserID, DisplayName: cred.DisplayName},
			Data:          previewData,
			Warnings:      colocWarns,
			Outcome:       "dry_run",
		}, nil
	}

	if spec.IdempotencyMode == catalog.IdempotencyUUID && idempotencyKey == "" {
		idempotencyKey = uuid.NewString()
	}

	// 7. 通过编译器隔离的 internal/transport 发起真实请求
	callResp, err := e.transport.Do(ctx, transport.CallParams{
		Spec:           spec,
		BaseURL:        baseURL,
		HostWebOrigin:  profile.HostWebOrigin,
		BearerToken:    cred.Token,
		IdempotencyKey: idempotencyKey,
		PathParams:     req.PathParams,
		QueryParams:    req.QueryParams,
		Body:           req.Body,
		FormFields:     req.FormFields,
		FormFiles:      req.FormFiles,
	})
	if err != nil {
		ce := output.AsCLIError(err)
		ce.Profile = profile.Name
		ce.ServiceTarget = baseURL
		ce.Warnings = append(colocWarns, ce.Warnings...)
		return nil, ce
	}

	warns := append([]output.Warning{}, colocWarns...)
	warns = append(warns, callResp.Warnings...)
	return &Result{
		Operation:     spec,
		Profile:       profile.Name,
		ServiceTarget: baseURL,
		User:          output.UserSummary{UserID: cred.UserID, DisplayName: cred.DisplayName},
		Data:          callResp.Data,
		Warnings:      warns,
		Outcome:       callResp.Outcome,
		CommandID:     callResp.CommandID,
	}, nil
}
