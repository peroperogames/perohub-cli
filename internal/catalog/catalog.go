package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
)

//go:embed catalog.json
var embeddedCatalogJSON []byte

// Kind 显式声明操作是读还是写（绝不凭 HTTP Method 推导）。
type Kind string

const (
	KindRead  Kind = "read"
	KindWrite Kind = "write"
)

// RiskTier 定义四级+首版封锁风险分级。
type RiskTier string

const (
	RiskRead              RiskTier = "read"
	RiskLowRiskWrite      RiskTier = "low-risk-write"
	RiskHighRiskWrite     RiskTier = "high-risk-write"
	RiskIrreversibleWrite RiskTier = "irreversible-write"
	RiskTestOnlyWrite     RiskTier = "test-only-write"
	RiskProdBlockedV1     RiskTier = "prod-blocked-v1"
)

// Protocol 定义后端响应与错误解析协议。
type Protocol string

const (
	ProtocolPerohubREST Protocol = "perohub-rest"
	ProtocolLegacyCode  Protocol = "legacy-code"
)

// IdempotencyMode 定义不同后端的幂等键约束。
type IdempotencyMode string

const (
	IdempotencyNone      IdempotencyMode = "none"
	IdempotencyUUID      IdempotencyMode = "uuid-command-id"
	IdempotencyTaskKey64 IdempotencyMode = "task-key-64"
)

// ParamSpec 描述路径参数、查询参数或 Body 字段约束。
type ParamSpec struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"` // string | integer | boolean | array | object
	Required    bool     `json:"required,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Description string   `json:"description,omitempty"`
}

// OperationSpec 是单一操作注册表的权威定义。Shortcut、原子命令与 api <operationId> 全部共享此表。
type OperationSpec struct {
	ID                     string               `json:"id"`
	Domain                 string               `json:"domain"`
	ModuleID               string               `json:"moduleId,omitempty"`
	ServiceTarget          config.ServiceTarget `json:"serviceTarget"`
	Protocol               Protocol             `json:"protocol"`
	Method                 string               `json:"method"`
	PathTemplate           string               `json:"pathTemplate"`
	Kind                   Kind                 `json:"kind"`
	RiskTier               RiskTier             `json:"riskTier"`
	IdempotencyMode        IdempotencyMode      `json:"idempotencyMode"`
	RequiresOptimisticLock bool                 `json:"requiresOptimisticLock,omitempty"`
	TestOnly               bool                 `json:"testOnly,omitempty"`
	BlockedInV1            bool                 `json:"blockedInV1,omitempty"`
	BlockReason            string               `json:"blockReason,omitempty"`
	RequiresReason         bool                 `json:"requiresReason,omitempty"`
	Permission             string               `json:"permission,omitempty"`
	Summary                string               `json:"summary"`
	Notes                  string               `json:"notes,omitempty"`
	SourceRef              string               `json:"sourceRef,omitempty"`
	PathParams             []ParamSpec          `json:"pathParams,omitempty"`
	QueryParams            []ParamSpec          `json:"queryParams,omitempty"`
	BodyParams             []ParamSpec          `json:"bodyParams,omitempty"`
	ContentType            string               `json:"contentType,omitempty"` // application/json (默认) | multipart/form-data
}

// CatalogData 是 catalog.json 的顶层结构。
type CatalogData struct {
	SchemaVersion int             `json:"schemaVersion"`
	GeneratedBy   string          `json:"generatedBy"`
	Operations    []OperationSpec `json:"operations"`
}

// Registry 提供 O(1) 查询与只读自省。
type Registry struct {
	ops   map[string]OperationSpec
	order []string
}

// DefaultRegistry 加载 go:embed 嵌入的操作注册表。
func DefaultRegistry() (*Registry, error) {
	return LoadFromBytes(embeddedCatalogJSON)
}

// LoadFromBytes 从 JSON 字节构建并校验注册表。
func LoadFromBytes(raw []byte) (*Registry, error) {
	var data CatalogData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("解析操作注册表失败: %w", err)
	}
	reg := &Registry{
		ops:   make(map[string]OperationSpec, len(data.Operations)),
		order: make([]string, 0, len(data.Operations)),
	}
	for _, op := range data.Operations {
		if op.ID == "" {
			return nil, fmt.Errorf("注册表存在空 operationId")
		}
		if _, dup := reg.ops[op.ID]; dup {
			return nil, fmt.Errorf("注册表存在重复 operationId: %s", op.ID)
		}
		if op.Kind != KindRead && op.Kind != KindWrite {
			return nil, fmt.Errorf("操作 %s 缺少合法 kind（read/write）", op.ID)
		}
		if op.RiskTier == "" {
			return nil, fmt.Errorf("操作 %s 缺少显式 riskTier", op.ID)
		}
		// 防御性规则：禁止注册 /internal/ 等宿主内部端点
		if strings.Contains(strings.ToLower(op.PathTemplate), "/internal/") {
			return nil, fmt.Errorf("安全禁止：操作 %s 指向内部路径 %s", op.ID, op.PathTemplate)
		}
		reg.ops[op.ID] = op
		reg.order = append(reg.order, op.ID)
	}
	sort.Strings(reg.order)
	return reg, nil
}

// Get 查找已登记操作；未登记操作一律拒绝执行。
func (r *Registry) Get(id string) (OperationSpec, error) {
	op, ok := r.ops[strings.TrimSpace(id)]
	if !ok {
		return OperationSpec{}, output.NewError(output.ExitValidation, "validation", "unregistered_operation",
			fmt.Sprintf("操作 %q 未在 Perohub CLI 安全操作注册表中登记，已拒绝执行", id),
			"请运行 perohub-cli schema 列出所有已登记操作；CLI 禁止任意路径裸调以防止绕过风险门禁")
	}
	return op, nil
}

// List 返回按 domain 可选过滤的已登记操作清单。
func (r *Registry) List(domain string) []OperationSpec {
	domain = strings.ToLower(strings.TrimSpace(domain))
	out := make([]OperationSpec, 0, len(r.order))
	for _, id := range r.order {
		op := r.ops[id]
		if domain != "" && strings.ToLower(op.Domain) != domain {
			continue
		}
		out = append(out, op)
	}
	return out
}

// ValidateInput 校验路径参数、查询参数与 JSON Body / Multipart 表单的必填字段和枚举约束。
func (op OperationSpec) ValidateInput(pathParams map[string]string, queryParams map[string][]string, body map[string]any, formFields map[string]string, formFiles map[string]string) error {
	for _, spec := range op.PathParams {
		val := strings.TrimSpace(pathParams[spec.Name])
		if spec.Required && val == "" {
			return output.NewError(output.ExitValidation, "validation", "missing_path_param",
				fmt.Sprintf("操作 %s 缺少必填路径参数 %q", op.ID, spec.Name),
				"请运行 perohub-cli schema "+op.ID+" 查看参数定义")
		}
		if val != "" && (strings.Contains(val, "/") || strings.Contains(val, "..")) {
			return output.NewError(output.ExitValidation, "validation", "invalid_path_param",
				fmt.Sprintf("路径参数 %q 包含非法字符 %q", spec.Name, val), "")
		}
	}
	for _, spec := range op.QueryParams {
		vals := queryParams[spec.Name]
		if spec.Required && (len(vals) == 0 || strings.TrimSpace(vals[0]) == "") {
			return output.NewError(output.ExitValidation, "validation", "missing_query_param",
				fmt.Sprintf("操作 %s 缺少必填查询参数 %q", op.ID, spec.Name), "")
		}
		if len(spec.Enum) > 0 && len(vals) > 0 {
			for _, v := range vals {
				if !containsString(spec.Enum, v) {
					return output.NewError(output.ExitValidation, "validation", "invalid_enum",
						fmt.Sprintf("查询参数 %q 取值 %q 不在允许列表 %v 中", spec.Name, v, spec.Enum), "")
				}
			}
		}
	}
	for _, spec := range op.BodyParams {
		val, exists := body[spec.Name]
		if !exists {
			if fv, ok := formFields[spec.Name]; ok && strings.TrimSpace(fv) != "" {
				val, exists = fv, true
			} else if fp, ok := formFiles[spec.Name]; ok && strings.TrimSpace(fp) != "" {
				val, exists = fp, true
			}
		}
		if spec.Required && (!exists || val == nil || (spec.Type == "string" && strings.TrimSpace(fmt.Sprint(val)) == "")) {
			return output.NewError(output.ExitValidation, "validation", "missing_body_field",
				fmt.Sprintf("操作 %s 缺少必填请求体/表单字段 %q", op.ID, spec.Name),
				"请运行 perohub-cli schema "+op.ID+" 查看请求体 Schema")
		}
		if exists && val != nil && len(spec.Enum) > 0 {
			sv := fmt.Sprint(val)
			if !containsString(spec.Enum, sv) {
				return output.NewError(output.ExitValidation, "validation", "invalid_enum",
					fmt.Sprintf("请求体字段 %q 取值 %q 不在允许列表 %v 中", spec.Name, sv, spec.Enum), "")
			}
		}
	}
	if op.RequiresReason {
		reason, _ := body["reason"].(string)
		if strings.TrimSpace(reason) == "" {
			reason = formFields["reason"]
		}
		if strings.TrimSpace(reason) == "" {
			return output.NewError(output.ExitValidation, "validation", "missing_reason",
				fmt.Sprintf("操作 %s 必须提供非空审计原因 reason", op.ID),
				"请通过 --reason \"<原因>\" 说明本次操作用途")
		}
	}
	return nil
}

// RequiresConfirmation 判断该操作是否必须走 Preview -> ConfirmToken（exit 10）门禁。
func (op OperationSpec) RequiresConfirmation() bool {
	if op.Kind == KindRead {
		return false
	}
	switch op.RiskTier {
	case RiskHighRiskWrite, RiskIrreversibleWrite, RiskTestOnlyWrite, RiskProdBlockedV1:
		return true
	default:
		return false
	}
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
