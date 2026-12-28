package executor

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/peroperogames/perohub-cli/internal/output"
)

const (
	ConfirmTokenTTL    = 5 * time.Minute
	ConfirmTokenPrefix = "phcfm_"
)

// ConfirmBinding 记录一次写操作预览锁定的完整安全上下文与原始命令编号。
// 确认执行时必须重新核验全部绑定字段，目标或参数发生任意漂移均立即作废。
type ConfirmBinding struct {
	TokenID        string              `json:"tokenId"`
	ActorUserID    string              `json:"actorUserId"`
	Profile        string              `json:"profile"`
	ServiceBaseURL string              `json:"serviceBaseUrl"`
	ProjectID      string              `json:"projectId,omitempty"`
	EnvironmentID  string              `json:"environmentId,omitempty"`
	PosID          string              `json:"posId,omitempty"`
	Production     bool                `json:"production"`
	OperationID    string              `json:"operationId"`
	ParamsSHA256   string              `json:"paramsSha256"`
	CommandID      string              `json:"commandId"`
	IssuedAt       int64               `json:"issuedAt"`
	ExpiresAt      int64               `json:"expiresAt"`
	Consumed       bool                `json:"consumed,omitempty"`
	PathParams     map[string]string   `json:"pathParams,omitempty"`
	QueryParams    map[string][]string `json:"queryParams,omitempty"`
	Body           map[string]any      `json:"body,omitempty"`
	FormFields     map[string]string   `json:"formFields,omitempty"`
	FormFiles      map[string]string   `json:"formFiles,omitempty"`
}

// ConfirmStore 管理短期有效的 Preview-Bound Confirmation Token（HMAC 签名 + 本地单次消费落盘）。
type ConfirmStore struct {
	Dir string
	Now func() time.Time
}

// NewConfirmStore 在配置目录下初始化确认凭据存储。
func NewConfirmStore(configDir string) *ConfirmStore {
	return &ConfirmStore{
		Dir: filepath.Join(configDir, "confirmations"),
		Now: time.Now,
	}
}

func (s *ConfirmStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *ConfirmStore) hmacKey() ([]byte, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(s.Dir, ".hmac.key")
	if raw, err := os.ReadFile(keyPath); err == nil && len(raw) >= 32 {
		return raw[:32], nil
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(s.Dir, ".key-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	_ = tmp.Chmod(0o600)
	_, _ = tmp.Write(key)
	_ = tmp.Sync()
	_ = tmp.Close()
	if err := os.Rename(tmpName, keyPath); err != nil {
		_ = os.Remove(tmpName)
		return nil, err
	}
	return key, nil
}

// Issue 创建绑定到具体请求与命令编号的短期确认凭据。
func (s *ConfirmStore) Issue(b ConfirmBinding) (string, ConfirmBinding, error) {
	key, err := s.hmacKey()
	if err != nil {
		return "", ConfirmBinding{}, err
	}
	now := s.now()
	if b.TokenID == "" {
		b.TokenID = uuid.NewString()
	}
	if b.CommandID == "" {
		b.CommandID = uuid.NewString()
	}
	b.IssuedAt = now.Unix()
	b.ExpiresAt = now.Add(ConfirmTokenTTL).Unix()
	b.Consumed = false

	payload, err := json.Marshal(b)
	if err != nil {
		return "", ConfirmBinding{}, err
	}
	mac := computeHMAC(key, payload)
	token := ConfirmTokenPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac)

	if err := s.writeRecord(b); err != nil {
		return "", ConfirmBinding{}, err
	}
	return token, b, nil
}

// LoadAndVerify 校验确认凭据的 HMAC 签名、有效期与未消费状态，并返回其原始绑定上下文。
func (s *ConfirmStore) LoadAndVerify(token string) (*ConfirmBinding, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, ConfirmTokenPrefix) {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_confirm_token",
			"确认凭据格式无效", "请先使用 --dry-run 生成绑定本次操作的 confirmToken")
	}
	parts := strings.SplitN(strings.TrimPrefix(token, ConfirmTokenPrefix), ".", 2)
	if len(parts) != 2 {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_confirm_token",
			"确认凭据结构损坏", "请重新运行 --dry-run 生成新的 confirmToken")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_confirm_token",
			"无法解码确认凭据", "")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_confirm_token",
			"无法解码确认凭据签名", "")
	}
	key, err := s.hmacKey()
	if err != nil {
		return nil, err
	}
	expected := computeHMAC(key, payload)
	if !hmac.Equal(sig, expected) {
		return nil, output.NewError(output.ExitPermission, "security", "confirm_token_tampered",
			"确认凭据签名校验失败，已拒绝执行", "请重新运行 --dry-run 生成新的 confirmToken")
	}
	var b ConfirmBinding
	if err := json.Unmarshal(payload, &b); err != nil {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_confirm_token",
			"确认凭据载荷损坏", "")
	}
	if s.now().Unix() > b.ExpiresAt {
		return nil, output.NewError(output.ExitError, "confirmation", "confirm_token_expired",
			"确认凭据已超过 5 分钟有效期，已作废", "请重新执行 --dry-run 核对最新现状并生成新凭据")
	}
	// 核对本地单次消费账本
	stored, err := s.readRecord(b.TokenID)
	if err != nil {
		return nil, output.NewError(output.ExitError, "confirmation", "confirm_token_unknown",
			"本地未找到该确认凭据记录（可能已被清理或来自其他环境）", "请重新执行 --dry-run 生成新凭据")
	}
	if stored.Consumed {
		return nil, output.NewError(output.ExitError, "confirmation", "confirm_token_replayed",
			fmt.Sprintf("确认凭据 %s 已被消费过，禁止重复执行（原始 commandId=%s）", b.TokenID, stored.CommandID),
			"如需再次操作请重新运行 --dry-run 预览并确认")
	}
	return stored, nil
}

// VerifyMatchesCurrent 将确认凭据与实时复核后的当前目标与参数逐项比对，任一漂移立即作废拒绝。
func (s *ConfirmStore) VerifyMatchesCurrent(stored *ConfirmBinding, current ConfirmBinding) error {
	var drifts []string
	check := func(name, want, got string) {
		if want != got {
			drifts = append(drifts, fmt.Sprintf("%s（预览=%q，当前=%q）", name, want, got))
		}
	}
	check("actorUserId", stored.ActorUserID, current.ActorUserID)
	check("profile", stored.Profile, current.Profile)
	check("serviceBaseUrl", stored.ServiceBaseURL, current.ServiceBaseURL)
	check("projectId", stored.ProjectID, current.ProjectID)
	check("environmentId", stored.EnvironmentID, current.EnvironmentID)
	check("posId", stored.PosID, current.PosID)
	check("operationId", stored.OperationID, current.OperationID)
	check("paramsSha256", stored.ParamsSHA256, current.ParamsSHA256)
	if stored.Production != current.Production {
		drifts = append(drifts, fmt.Sprintf("production（预览=%v，当前=%v）", stored.Production, current.Production))
	}
	if len(drifts) > 0 {
		_ = s.MarkConsumed(stored.TokenID)
		return output.NewError(output.ExitError, "conflict", "confirm_target_drifted",
			"预览与确认执行之间目标或参数发生变更，确认凭据已立即作废："+strings.Join(drifts, "；"),
			"请重新执行 --dry-run 核对最新环境绑定与参数后再确认")
	}
	return nil
}

// MarkConsumed 将确认凭据标记为已消费，防止重放。
func (s *ConfirmStore) MarkConsumed(tokenID string) error {
	rec, err := s.readRecord(tokenID)
	if err != nil {
		return err
	}
	rec.Consumed = true
	return s.writeRecord(*rec)
}

func (s *ConfirmStore) recordPath(tokenID string) (string, error) {
	if strings.Contains(tokenID, "..") || strings.ContainsAny(tokenID, `/\`) {
		return "", errors.New("非法 tokenId")
	}
	return filepath.Join(s.Dir, tokenID+".json"), nil
}

func (s *ConfirmStore) writeRecord(b ConfirmBinding) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	p, err := s.recordPath(b.TokenID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".cfm-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Chmod(0o600)
	_, _ = tmp.Write(data)
	_ = tmp.Sync()
	_ = tmp.Close()
	return os.Rename(tmpName, p)
}

func (s *ConfirmStore) readRecord(tokenID string) (*ConfirmBinding, error) {
	p, err := s.recordPath(tokenID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var b ConfirmBinding
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

// CanonicalParamsHash 对路径参数、查询参数、JSON Body、表单字段及上传文件精确 SHA-256 摘要进行绑定。
func CanonicalParamsHash(pathParams map[string]string, queryParams map[string][]string, body map[string]any, formFields map[string]string, formFiles map[string]string) string {
	normQuery := make(map[string][]string, len(queryParams))
	for k, vals := range queryParams {
		cp := append([]string(nil), vals...)
		sort.Strings(cp)
		normQuery[k] = cp
	}
	fileDigests := map[string]string{}
	for field, localPath := range formFiles {
		fileDigests[field] = hashLocalFile(localPath)
	}
	wrapper := map[string]any{
		"path":       pathParams,
		"query":      normQuery,
		"body":       body,
		"formFields": formFields,
		"formFiles":  fileDigests,
	}
	// Go encoding/json 对 map key 保证字典序确定性序列化。
	raw, _ := json.Marshal(wrapper)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func hashLocalFile(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	f, err := os.Open(abs)
	if err != nil {
		return "missing:" + abs
	}
	defer f.Close()
	h := sha256.New()
	n, _ := io.Copy(h, f)
	return fmt.Sprintf("%s|%d|%s", abs, n, hex.EncodeToString(h.Sum(nil)))
}

func computeHMAC(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}
