package clie2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/config"
)

const EnvFixturePath = "PEROHUB_E2E_FIXTURE"

// TargetAllowlistFixture 是实境 L2/L3 E2E 的硬隔离指纹锁。
// 禁止仅凭 `--profile test` 放行写测试；缺任一必填字段或与真实服务地址不匹配时，实境测试自动跳过或拒执。
type TargetAllowlistFixture struct {
	Profile               string `json:"profile"`
	AllowedHostOrigin     string `json:"allowedHostOrigin"`
	AllowedServiceBaseURL string `json:"allowedServiceBaseUrl"`
	AllowedProjectID      string `json:"allowedProjectId"`
	AllowedAccountUserID  string `json:"allowedAccountUserId"`
	// L2 Assets 只读夹具（1~2 个小文件，防止触发 100710 异常下载预警）
	AssetsSampleFileID string `json:"assetsSampleFileId,omitempty"`
	// L3 Admin 测试服发道具专用夹具
	AllowedEnvironmentID string `json:"allowedEnvironmentId,omitempty"`
	AllowedPosID         string `json:"allowedPosId,omitempty"`
	AllowedTestPlayerID  string `json:"allowedTestPlayerId,omitempty"`
	AllowedTestItemSlug  string `json:"allowedTestItemSlug,omitempty"`
}

// LoadFixture 从 PEROHUB_E2E_FIXTURE 指定的 JSON 文件加载目标指纹锁。未配置时返回 nil。
func LoadFixture() (*TargetAllowlistFixture, error) {
	p := strings.TrimSpace(os.Getenv(EnvFixturePath))
	if p == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("读取 E2E 夹具文件 %s 失败: %w", p, err)
	}
	var f TargetAllowlistFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("解析 E2E 夹具失败: %w", err)
	}
	return &f, nil
}

// ValidateReadOnly 校验 L2 受控只读探活所需隔离条件。
func (f *TargetAllowlistFixture) ValidateReadOnly(prof config.Profile, target config.ServiceTarget) error {
	if f == nil {
		return errors.New("未配置 PEROHUB_E2E_FIXTURE 夹具")
	}
	if strings.TrimSpace(f.AllowedHostOrigin) == "" || strings.TrimSpace(f.AllowedServiceBaseURL) == "" ||
		strings.TrimSpace(f.AllowedProjectID) == "" || strings.TrimSpace(f.AllowedAccountUserID) == "" {
		return errors.New("夹具缺少必填字段（allowedHostOrigin / allowedServiceBaseUrl / allowedProjectId / allowedAccountUserId）")
	}
	if !strings.EqualFold(strings.TrimRight(prof.HostWebOrigin, "/"), strings.TrimRight(f.AllowedHostOrigin, "/")) {
		return fmt.Errorf("宿主来源不匹配（profile=%s, allowlist=%s）", prof.HostWebOrigin, f.AllowedHostOrigin)
	}
	actualBase, err := prof.ResolveBaseURL(target)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimRight(actualBase, "/"), strings.TrimRight(f.AllowedServiceBaseURL, "/")) {
		return fmt.Errorf("模块实际服务地址不匹配（actual=%s, allowlist=%s）", actualBase, f.AllowedServiceBaseURL)
	}
	return nil
}

// ValidateAdminWrite 校验 L3 Admin 测试服发道具写验收硬门槛：严禁指向生产域名或缺少测试服专用指纹。
func (f *TargetAllowlistFixture) ValidateAdminWrite(prof config.Profile) error {
	if err := f.ValidateReadOnly(prof, config.TargetAdmin); err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimRight(f.AllowedHostOrigin, "/"), config.DefaultProdHostOrigin) || strings.EqualFold(f.Profile, "prod") {
		return errors.New("禁止向生产 Perohub 入口执行自动化写验收")
	}
	if strings.TrimSpace(f.AllowedEnvironmentID) == "" || strings.TrimSpace(f.AllowedPosID) == "" ||
		strings.TrimSpace(f.AllowedTestPlayerID) == "" || strings.TrimSpace(f.AllowedTestItemSlug) == "" {
		return errors.New("Admin 写验收夹具缺少必填测试服字段（allowedEnvironmentId / allowedPosId / allowedTestPlayerId / allowedTestItemSlug）")
	}
	return nil
}

// RequireFixtureOrSkip 在缺少或未通过目标指纹锁时跳过实境测试，绝不误触共享业务数据。
func RequireFixtureOrSkip(t *testing.T, target config.ServiceTarget, requireAdminWrite bool) (*TargetAllowlistFixture, config.Profile) {
	t.Helper()
	fix, err := LoadFixture()
	if err != nil {
		t.Fatalf("加载 E2E 夹具出错: %v", err)
	}
	if fix == nil {
		t.Skipf("跳过实境 E2E：未设置 %s（未满足 Target Allowlist Fixture 隔离守卫，只运行 L1 Mock 契约测试）", EnvFixturePath)
	}
	cfgDir, err := config.ResolveConfigDir("")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	profName := fix.Profile
	if profName == "" {
		profName = "test"
	}
	prof, ok := cfg.Profiles[profName]
	if !ok {
		t.Skipf("跳过实境 E2E：Profile %q 不存在", profName)
	}
	if requireAdminWrite {
		if err := fix.ValidateAdminWrite(prof); err != nil {
			t.Skipf("跳过 Admin 写 E2E（隔离守卫阻断）：%v", err)
		}
	} else {
		if err := fix.ValidateReadOnly(prof, target); err != nil {
			t.Skipf("跳过只读 E2E（隔离守卫阻断）：%v", err)
		}
	}
	return fix, prof
}

// RunCLI 执行已编译的 perohub-cli 二进制并返回退出码、stdout 与 stderr。
func RunCLI(t *testing.T, binPath string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("执行 %s 失败: %v", binPath, err)
		}
	}
	return code, outBuf.String(), errBuf.String()
}
