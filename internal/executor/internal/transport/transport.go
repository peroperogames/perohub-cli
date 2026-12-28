package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/catalog"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// CreateDownloadAnomalyCode 是旧 CreateHub 触发日/周下载异常预警时的业务码（HTTP 200）。
const CreateDownloadAnomalyCode = 100710

// Client 是唯一负责为业务 API 注入 Bearer 令牌并解析双协议响应的底层传输器。
// 位于 internal/executor/internal/transport，受 Go 编译器 internal 可见性规则保护，
// 除 internal/executor 外，任何业务域或 CLI 命令代码均无法直接导入或调用本包。
type Client struct {
	HTTPClient *http.Client
}

// NewClient 创建底层认证传输客户端。
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{HTTPClient: httpClient}
}

// CallParams 封装一次单步远端调用所需的全部参数。
type CallParams struct {
	Spec           catalog.OperationSpec
	BaseURL        string
	HostWebOrigin  string
	BearerToken    string
	IdempotencyKey string
	PathParams     map[string]string
	QueryParams    map[string][]string
	Body           map[string]any
	FormFields     map[string]string
	FormFiles      map[string]string
}

// CallResponse 表示经过双协议抹平后的响应体与业务警告。
type CallResponse struct {
	HTTPStatus int
	Data       json.RawMessage
	Warnings   []output.Warning
	Outcome    string
	CommandID  string
}

func (c *Client) safeHTTP() *http.Client {
	base := c.HTTPClient
	if base == nil {
		base = &http.Client{Timeout: 30 * time.Second}
	}
	cp := *base
	// 严禁跨源或任意自动重定向，防止 Bearer 令牌泄露。
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &cp
}

// Do 执行已校验注册的业务请求，抹平新 Perohub REST 与旧 {code,msg,data} 双协议差异。
func (c *Client) Do(ctx context.Context, params CallParams) (*CallResponse, error) {
	fullURL, err := buildRequestURL(params.BaseURL, params.Spec.PathTemplate, params.PathParams, params.QueryParams)
	if err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	contentType := ""
	if len(params.FormFields) > 0 || len(params.FormFiles) > 0 {
		var mpBuf bytes.Buffer
		mw := multipart.NewWriter(&mpBuf)
		fKeys := make([]string, 0, len(params.FormFields))
		for k := range params.FormFields {
			fKeys = append(fKeys, k)
		}
		sort.Strings(fKeys)
		for _, k := range fKeys {
			if err := mw.WriteField(k, params.FormFields[k]); err != nil {
				return nil, output.NewError(output.ExitValidation, "validation", "multipart_field_failed",
					fmt.Sprintf("写入表单字段 %q 失败: %v", k, err), "")
			}
		}
		fileKeys := make([]string, 0, len(params.FormFiles))
		for k := range params.FormFiles {
			fileKeys = append(fileKeys, k)
		}
		sort.Strings(fileKeys)
		for _, field := range fileKeys {
			localPath := params.FormFiles[field]
			f, oErr := os.Open(localPath)
			if oErr != nil {
				return nil, output.NewError(output.ExitValidation, "validation", "open_upload_file_failed",
					fmt.Sprintf("无法读取上传文件 %q: %v", localPath, oErr), "")
			}
			part, pErr := mw.CreateFormFile(field, filepath.Base(localPath))
			if pErr != nil {
				_ = f.Close()
				return nil, pErr
			}
			_, cErr := io.Copy(part, f)
			_ = f.Close()
			if cErr != nil {
				return nil, output.NewError(output.ExitError, "io", "read_upload_file_failed",
					fmt.Sprintf("读取上传文件 %q 失败: %v", localPath, cErr), "")
			}
		}
		if err := mw.Close(); err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(mpBuf.Bytes())
		contentType = mw.FormDataContentType()
	} else if params.Body != nil && params.Spec.Method != http.MethodGet && params.Spec.Method != http.MethodHead {
		raw, mErr := json.Marshal(params.Body)
		if mErr != nil {
			return nil, output.NewError(output.ExitValidation, "validation", "marshal_body_failed",
				fmt.Sprintf("序列化请求体失败: %v", mErr), "")
		}
		bodyReader = bytes.NewReader(raw)
		contentType = "application/json"
	}

	req, err := http.NewRequestWithContext(ctx, params.Spec.Method, fullURL, bodyReader)
	if err != nil {
		return nil, output.NewError(output.ExitError, "network", "build_request_failed",
			fmt.Sprintf("构造请求失败: %v", err), "")
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if strings.TrimSpace(params.BearerToken) != "" {
		req.Header.Set("Authorization", "Bearer "+params.BearerToken)
	}
	// 仅在后端明确消费幂等键的协议中附加 Idempotency-Key（CreateHub 明确不发送）。
	if params.IdempotencyKey != "" && params.Spec.IdempotencyMode != catalog.IdempotencyNone {
		req.Header.Set("Idempotency-Key", params.IdempotencyKey)
	}

	resp, err := c.safeHTTP().Do(req)
	if err != nil {
		return nil, mapTransportNetworkError(params, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, mapTransportNetworkError(params, err)
	}

	// 仓外旧服务返回 401 时，按 module-auth.md 先向底座 /api/v1/me 核对令牌本身是否仍有效：
	// 底座认可 -> module_server_refused（不误清本地会话）；底座同样拒绝 -> token_expired。
	if resp.StatusCode == http.StatusUnauthorized && params.Spec.Protocol == catalog.ProtocolLegacyCode && params.HostWebOrigin != "" {
		if hostAccepts := c.probeHostMe(ctx, params.HostWebOrigin, params.BearerToken); hostAccepts {
			return nil, &output.CLIError{
				ExitCode: output.ExitPermission,
				Detail: output.ErrorDetail{
					Type:       "authorization",
					Subtype:    "module_server_refused",
					HTTPStatus: http.StatusUnauthorized,
					Message:    fmt.Sprintf("旧业务服务 %s 拒绝请求（HTTP 401），但 Perohub 底座仍认可当前令牌，未清除本地登录态", params.Spec.ServiceTarget),
					Hint:       "请检查对应旧服务网关状态或您的业务模块准入资格，无需重复退出登录",
					Action:     params.Spec.ID,
				},
			}
		}
	}

	if params.Spec.Protocol == catalog.ProtocolLegacyCode {
		return parseLegacyResponse(params, resp.StatusCode, respBytes)
	}
	return parsePerohubRESTResponse(params, resp.StatusCode, respBytes)
}

func (c *Client) probeHostMe(ctx context.Context, hostOrigin, token string) bool {
	if strings.TrimSpace(hostOrigin) == "" || strings.TrimSpace(token) == "" {
		return false
	}
	u := strings.TrimRight(hostOrigin, "/") + "/api/v1/me"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.safeHTTP().Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func mapTransportNetworkError(params CallParams, err error) error {
	// 对带幂等命令编号的写操作，网络超时/连接断开意味着结果未知（unknown），绝不能引导换新 UUID 重试！
	if params.Spec.Kind == catalog.KindWrite && params.IdempotencyKey != "" {
		return &output.CLIError{
			ExitCode: output.ExitError,
			Detail: output.ErrorDetail{
				Type:           "upstream",
				Subtype:        "write_outcome_unknown",
				Outcome:        "unknown",
				CommandID:      params.IdempotencyKey,
				UpstreamReason: "network_timeout_or_interrupted",
				Message:        fmt.Sprintf("写操作 %s 在传输过程中超时或连接中断（%v），服务端可能已生效（outcome=unknown）", params.Spec.ID, err),
				Hint:           fmt.Sprintf("请勿更换新 UUID 重试！请先查询审计日志或使用原 commandId=%s 核实执行结果", params.IdempotencyKey),
				Action:         params.Spec.ID,
			},
		}
	}
	return output.NewError(output.ExitError, "network", "request_failed",
		fmt.Sprintf("调用 %s 失败: %v", params.Spec.ID, err), "")
}

func parseLegacyResponse(params CallParams, statusCode int, raw []byte) (*CallResponse, error) {
	if statusCode == http.StatusUnauthorized {
		return nil, &output.CLIError{
			ExitCode: output.ExitAuth,
			Detail: output.ErrorDetail{
				Type:       "authentication",
				Subtype:    "token_expired",
				HTTPStatus: statusCode,
				Message:    "认证失败或令牌已过期（HTTP 401）",
				Hint:       "请重新运行 perohub-cli auth login",
				Action:     params.Spec.ID,
			},
		}
	}

	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		if statusCode >= 200 && statusCode < 300 {
			return nil, output.NewError(output.ExitError, "upstream", "invalid_legacy_json",
				fmt.Sprintf("旧服务 %s 返回了无法解析的非 JSON 响应（HTTP %d）", params.Spec.ID, statusCode), "")
		}
		return nil, &output.CLIError{
			ExitCode: exitCodeForHTTP(statusCode),
			Detail: output.ErrorDetail{
				Type:       errTypeForHTTP(statusCode),
				Subtype:    "upstream_http_error",
				HTTPStatus: statusCode,
				Message:    fmt.Sprintf("旧服务返回 HTTP %d", statusCode),
				Action:     params.Spec.ID,
			},
		}
	}

	// CreateHub 下载异常预警（code == 100710）：保留业务预警语义，交由上层立即中止剩余批次并返回已完成清单。
	if env.Code == CreateDownloadAnomalyCode {
		msg := env.Msg
		if strings.TrimSpace(msg) == "" {
			msg = "下载数量超出预警范围，已触发异常下载预警"
		}
		return &CallResponse{
			HTTPStatus: statusCode,
			Data:       defaultJSONData(env.Data),
			Warnings: []output.Warning{
				{
					Code:    "create_download_anomaly",
					Message: msg,
					Hint:    "已自动中止后续批次下载，请勿重复上报或继续批量拉取",
				},
			},
			Outcome: "succeeded",
		}, nil
	}

	if statusCode >= 200 && statusCode < 300 && env.Code == 0 {
		return &CallResponse{
			HTTPStatus: statusCode,
			Data:       defaultJSONData(env.Data),
			Outcome:    "succeeded",
		}, nil
	}

	// 提取 Task 等新式旧接口的结构化失败体（data.reason / data.message / data.field / data.current_version）
	var errData struct {
		Reason         string `json:"reason"`
		Message        string `json:"message"`
		Field          string `json:"field"`
		CurrentVersion *int64 `json:"current_version"`
	}
	_ = json.Unmarshal(env.Data, &errData)

	msg := strings.TrimSpace(errData.Message)
	if msg == "" {
		msg = strings.TrimSpace(env.Msg)
	}
	if msg == "" {
		msg = fmt.Sprintf("上游旧服务返回业务错误（HTTP %d，code=%d）", statusCode, env.Code)
	}
	subtype := strings.ToLower(strings.TrimSpace(errData.Reason))
	if subtype == "" {
		subtype = fmt.Sprintf("legacy_code_%d", env.Code)
	}
	exitCode := exitCodeForHTTP(statusCode)
	errType := errTypeForHTTP(statusCode)
	hint := ""
	switch errData.Reason {
	case "TASK_CONFLICT", "TASK_VERSION_CONFLICT":
		exitCode = output.ExitError
		errType = "conflict"
		if errData.CurrentVersion != nil {
			hint = fmt.Sprintf("目标已被修改（current_version=%d），请重新读取最新内容后再决定是否重试，禁止沿用旧 expected_version", *errData.CurrentVersion)
		}
	case "IDEMPOTENCY_KEY_REUSED":
		exitCode = output.ExitError
		errType = "conflict"
		hint = "该 Idempotency-Key 已被其他操作或不同参数占用，请核实后使用新键"
	case "TASK_DAILY_EXISTS", "TASK_DAILY_SCORED":
		exitCode = output.ExitError
		errType = "conflict"
		hint = "该记录为不可逆写入，首次保存后不允许修改或重复提交"
	case "TASK_FORBIDDEN", "TASK_ACTION_NOT_ALLOWED":
		exitCode = output.ExitPermission
		errType = "authorization"
	case "TASK_UNAUTHORIZED", "TASK_UNAUTHENTICATED":
		exitCode = output.ExitAuth
		errType = "authentication"
	}
	if statusCode == http.StatusOK && env.Code != 0 {
		// 旧服务常见 HTTP 200 + 非 0 code：绝不可返回 exit 0；保留已识别的 conflict/authorization/authentication 语义！
		if exitCode == output.ExitOK {
			exitCode = output.ExitError
		}
		if errType == "" || errType == "upstream" {
			errType = "upstream"
		}
	}

	return nil, &output.CLIError{
		ExitCode: exitCode,
		Detail: output.ErrorDetail{
			Type:           errType,
			Subtype:        subtype,
			HTTPStatus:     statusCode,
			UpstreamCode:   env.Code,
			UpstreamReason: errData.Reason,
			Outcome:        "refused",
			CommandID:      params.IdempotencyKey,
			Message:        msg,
			Hint:           hint,
			Action:         params.Spec.ID,
		},
	}
}

func parsePerohubRESTResponse(params CallParams, statusCode int, raw []byte) (*CallResponse, error) {
	if statusCode >= 200 && statusCode < 300 {
		return &CallResponse{
			HTTPStatus: statusCode,
			Data:       defaultJSONData(raw),
			Outcome:    "succeeded",
			CommandID:  params.IdempotencyKey,
		}, nil
	}

	var errBody struct {
		Error     string `json:"error"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		Outcome   string `json:"outcome"`
		PosReason string `json:"posReason"`
	}
	_ = json.Unmarshal(raw, &errBody)
	code := firstNonEmpty(errBody.Error, errBody.Code)
	msg := firstNonEmpty(errBody.Message, code, fmt.Sprintf("Perohub 服务返回 HTTP %d", statusCode))

	// 严格对齐 modules/admin/server/src/core/operation-log.ts 的结果语义：
	// 1) pos_command_already_applied 表示同一 commandId 在 POS 侧已经成功生效！
	if code == "pos_command_already_applied" {
		return &CallResponse{
			HTTPStatus: statusCode,
			Data:       defaultJSONData(raw),
			Outcome:    "succeeded",
			CommandID:  params.IdempotencyKey,
			Warnings: []output.Warning{
				{
					Code:    "pos_command_already_applied",
					Message: fmt.Sprintf("命令 %s 已在 POS 侧执行成功（幂等重放命中），请直接核对目标现状", params.IdempotencyKey),
				},
			},
		}, nil
	}

	// 2) pos_command_in_progress / pos_timeout / pos_unavailable 属于结果未知（unknown），禁止自动换新 UUID 重试！
	if code == "pos_command_in_progress" || code == "pos_timeout" || code == "pos_unavailable" {
		return nil, &output.CLIError{
			ExitCode: output.ExitError,
			Detail: output.ErrorDetail{
				Type:           "upstream",
				Subtype:        code,
				HTTPStatus:     statusCode,
				UpstreamReason: firstNonEmpty(errBody.PosReason, code),
				Outcome:        "unknown",
				CommandID:      params.IdempotencyKey,
				Message:        fmt.Sprintf("运营后台写操作结果未知（%s）：服务端可能仍在处理或已生效", code),
				Hint:           fmt.Sprintf("禁止自动生成新 UUID 重试！请使用 perohub-cli api admin.operation_log.list 核对 commandId=%s 的最终审计结果", params.IdempotencyKey),
				Action:         params.Spec.ID,
			},
		}
	}

	exitCode := exitCodeForHTTP(statusCode)
	errType := errTypeForHTTP(statusCode)
	hint := ""
	switch code {
	case "authentication_required":
		exitCode = output.ExitAuth
		errType = "authentication"
		hint = "请运行 perohub-cli auth login 重新登录"
	case "member_not_authorized", "identity_inactive", "module_access_denied", "forbidden":
		exitCode = output.ExitPermission
		errType = "authorization"
		hint = "当前账号缺少该模块/项目角色或已被停用，请联系模块管理员或超级管理员"
	case "test_environment_only":
		exitCode = output.ExitPermission
		errType = "authorization"
		hint = "该操作仅允许在非生产（测试服）环境中执行"
	case "production_write_required":
		exitCode = output.ExitPermission
		errType = "authorization"
		hint = "缺少 production.write 权限（且 MVP v1 已硬关闭所有生产写操作）"
	case "environment_not_bound":
		exitCode = output.ExitError
		errType = "conflict"
		hint = "该项目尚未在目标环境中绑定 POS 应用，请先运行 perohub-cli admin +envs 检查绑定状态"
	}

	outcome := errBody.Outcome
	if outcome == "" {
		outcome = "refused"
	}

	return nil, &output.CLIError{
		ExitCode: exitCode,
		Detail: output.ErrorDetail{
			Type:           errType,
			Subtype:        firstNonEmpty(code, fmt.Sprintf("http_%d", statusCode)),
			HTTPStatus:     statusCode,
			UpstreamReason: errBody.PosReason,
			Outcome:        outcome,
			CommandID:      params.IdempotencyKey,
			Message:        msg,
			Hint:           hint,
			Action:         params.Spec.ID,
		},
	}
}

func buildRequestURL(baseURL, pathTemplate string, pathParams map[string]string, queryParams map[string][]string) (string, error) {
	resolvedPath := pathTemplate
	for k, v := range pathParams {
		placeholder := ":" + k
		if strings.Contains(resolvedPath, placeholder) {
			resolvedPath = strings.ReplaceAll(resolvedPath, placeholder, url.PathEscape(v))
		}
	}
	if strings.Contains(resolvedPath, "/:") {
		return "", errors.New("路径模板仍有未填充的路径参数: " + resolvedPath)
	}
	base := strings.TrimRight(baseURL, "/")
	if !strings.HasPrefix(resolvedPath, "/") {
		resolvedPath = "/" + resolvedPath
	}
	u, err := url.Parse(base + resolvedPath)
	if err != nil {
		return "", err
	}
	if len(queryParams) > 0 {
		q := u.Query()
		for k, vals := range queryParams {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func defaultJSONData(raw []byte) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(trimmed)
}

func exitCodeForHTTP(status int) int {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return output.ExitValidation
	case http.StatusUnauthorized:
		return output.ExitAuth
	case http.StatusForbidden:
		return output.ExitPermission
	default:
		return output.ExitError
	}
}

func errTypeForHTTP(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "validation"
	case http.StatusUnauthorized:
		return "authentication"
	case http.StatusForbidden:
		return "authorization"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	default:
		return "upstream"
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
