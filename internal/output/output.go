package output

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"
)

// 统一退出码契约（对标 lark-cli，同时覆盖新旧 Perohub 双协议）。
const (
	ExitOK           = 0
	ExitError        = 1
	ExitValidation   = 2
	ExitAuth         = 3
	ExitPermission   = 4
	ExitConfirmation = 10
)

// Format 表示输出格式，默认始终为 json（不随 TTY 自动切换，避免 Agent PTY 解析失败）。
type Format string

const (
	FormatJSON  Format = "json"
	FormatTable Format = "table"
	FormatPlain Format = "plain"
)

// ParseFormat 校验并规范化输出格式参数。
func ParseFormat(raw string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "json":
		return FormatJSON, nil
	case "table":
		return FormatTable, nil
	case "plain":
		return FormatPlain, nil
	default:
		return "", NewError(ExitValidation, "validation", "invalid_format",
			fmt.Sprintf("不支持的输出格式 %q，仅支持 json、table、plain", raw),
			"请使用 --format json、--format table 或 --format plain")
	}
}

// UserSummary 是信封中面向展示的最小用户信息。
type UserSummary struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName,omitempty"`
}

// Warning 表示需要 Agent 或用户立即感知、但不一定等同于整体失败的业务警告（例如 CreateHub 100710 下载预警、环境共址提示）。
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// Meta 承载列表分页与计数等附加信息。
type Meta struct {
	Count      *int   `json:"count,omitempty"`
	Total      *int   `json:"total,omitempty"`
	HasMore    *bool  `json:"hasMore,omitempty"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// SuccessEnvelope 是写往 stdout 的成功 JSON 信封。
type SuccessEnvelope struct {
	OK            bool         `json:"ok"`
	Profile       string       `json:"profile,omitempty"`
	ServiceTarget string       `json:"serviceTarget,omitempty"`
	User          *UserSummary `json:"user,omitempty"`
	Data          any          `json:"data"`
	Warnings      []Warning    `json:"warnings"`
	Meta          *Meta        `json:"meta,omitempty"`
}

// ErrorDetail 是写往 stderr 的结构化错误详情。
type ErrorDetail struct {
	Type           string `json:"type"`
	Subtype        string `json:"subtype,omitempty"`
	HTTPStatus     int    `json:"httpStatus,omitempty"`
	UpstreamCode   int    `json:"upstreamCode,omitempty"`
	UpstreamReason string `json:"upstreamReason,omitempty"`
	Outcome        string `json:"outcome,omitempty"`
	CommandID      string `json:"commandId,omitempty"`
	Message        string `json:"message"`
	Hint           string `json:"hint,omitempty"`
	Action         string `json:"action,omitempty"`
	Risk           string `json:"risk,omitempty"`
	ConfirmToken   string `json:"confirmToken,omitempty"`
	Preview        any    `json:"preview,omitempty"`
}

// ErrorEnvelope 是写往 stderr 的失败 JSON 信封。
type ErrorEnvelope struct {
	OK            bool        `json:"ok"`
	Profile       string      `json:"profile,omitempty"`
	ServiceTarget string      `json:"serviceTarget,omitempty"`
	Warnings      []Warning   `json:"warnings,omitempty"`
	Error         ErrorDetail `json:"error"`
}

// CLIError 是带有结构化退出码与错误信封的统一错误类型。
type CLIError struct {
	ExitCode      int
	Profile       string
	ServiceTarget string
	Warnings      []Warning
	Detail        ErrorDetail
}

func (e *CLIError) Error() string {
	if e == nil {
		return ""
	}
	return e.Detail.Message
}

// NewError 构造一个标准 CLIError。
func NewError(exitCode int, errType, subtype, message, hint string) *CLIError {
	return &CLIError{
		ExitCode: exitCode,
		Detail: ErrorDetail{
			Type:    errType,
			Subtype: subtype,
			Message: RedactSecrets(message),
			Hint:    hint,
		},
	}
}

// AsCLIError 把任意 error 规范化为 CLIError。
func AsCLIError(err error) *CLIError {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) {
		ce.Detail.Message = RedactSecrets(ce.Detail.Message)
		return ce
	}
	return NewError(ExitError, "internal", "unexpected_error", RedactSecrets(err.Error()), "")
}

// TableData 用于 table/plain 渲染的结构化表格视图。
type TableData struct {
	Headers []string
	Rows    [][]string
}

// WriteSuccess 按指定格式把成功结果写入 stdout。
func WriteSuccess(w io.Writer, format Format, env SuccessEnvelope, table *TableData) error {
	env.OK = true
	if env.Warnings == nil {
		env.Warnings = []Warning{}
	}
	switch format {
	case FormatTable:
		if table != nil {
			tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
			if len(table.Headers) > 0 {
				fmt.Fprintln(tw, strings.Join(table.Headers, "\t"))
			}
			for _, row := range table.Rows {
				fmt.Fprintln(tw, strings.Join(row, "\t"))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			for _, warn := range env.Warnings {
				fmt.Fprintf(w, "WARNING [%s]: %s\n", warn.Code, warn.Message)
			}
			return nil
		}
		return writeIndentedJSON(w, env)
	case FormatPlain:
		if table != nil {
			for _, row := range table.Rows {
				fmt.Fprintln(w, strings.Join(row, "\t"))
			}
			for _, warn := range env.Warnings {
				fmt.Fprintf(w, "WARNING\t%s\t%s\n", warn.Code, warn.Message)
			}
			return nil
		}
		return writeIndentedJSON(w, env)
	default:
		return writeIndentedJSON(w, env)
	}
}

// WriteError 将失败信封写入 stderr 并返回对应退出码。
func WriteError(w io.Writer, format Format, err error, profile, serviceTarget string) int {
	ce := AsCLIError(err)
	if ce.Profile == "" {
		ce.Profile = profile
	}
	if ce.ServiceTarget == "" {
		ce.ServiceTarget = serviceTarget
	}
	ce.Detail.Message = RedactSecrets(ce.Detail.Message)
	if ce.Detail.Hint != "" {
		ce.Detail.Hint = RedactSecrets(ce.Detail.Hint)
	}
	env := ErrorEnvelope{
		OK:            false,
		Profile:       ce.Profile,
		ServiceTarget: ce.ServiceTarget,
		Warnings:      ce.Warnings,
		Error:         ce.Detail,
	}
	if format == FormatTable || format == FormatPlain {
		fmt.Fprintf(w, "ERROR [%s/%s]: %s\n", env.Error.Type, env.Error.Subtype, env.Error.Message)
		if env.Error.Hint != "" {
			fmt.Fprintf(w, "HINT: %s\n", env.Error.Hint)
		}
		if env.Error.ConfirmToken != "" {
			fmt.Fprintf(w, "CONFIRM_TOKEN: %s\n", env.Error.ConfirmToken)
		}
		return ce.ExitCode
	}
	_ = writeIndentedJSON(w, env)
	return ce.ExitCode
}

func writeIndentedJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

var (
	reBearer  = regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+`)
	reJWT     = regexp.MustCompile(`\beyJ[A-Za-z0-9\-_]{8,}\.[A-Za-z0-9\-_]{8,}\.[A-Za-z0-9\-_]{8,}\b`)
	reSignURL = regexp.MustCompile(`https?://[^\s"'<>]+`)
)

// RedactSecrets 对日志、错误文本中的 Bearer Token、JWT 和带签名参数的 URL 进行脱敏。
func RedactSecrets(input string) string {
	if input == "" {
		return ""
	}
	s := reBearer.ReplaceAllString(input, "Bearer [REDACTED]")
	s = reJWT.ReplaceAllString(s, "[REDACTED_JWT]")
	s = reSignURL.ReplaceAllStringFunc(s, func(raw string) string {
		return RedactURL(raw)
	})
	return s
}

// RedactURL 去除 URL 中可能包含签名、令牌或密钥的 query 参数，防止签名 URL 泄漏到日志与 manifest。
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	if len(q) == 0 {
		return raw
	}
	sensitive := false
	for k := range q {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "sign") || strings.Contains(lk, "token") ||
			strings.Contains(lk, "secret") || strings.Contains(lk, "auth") ||
			lk == "key" || strings.HasSuffix(lk, "_key") || strings.HasSuffix(lk, "apikey") ||
			lk == "code" || strings.HasPrefix(lk, "q-") || strings.HasPrefix(lk, "x-cos-") {
			sensitive = true
			break
		}
	}
	if !sensitive {
		return raw
	}
	u.RawQuery = "redacted=1"
	u.Fragment = ""
	return u.String()
}
