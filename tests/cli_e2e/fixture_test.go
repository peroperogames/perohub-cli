package clie2e

import (
	"testing"

	"github.com/peroperogames/perohub-cli/internal/config"
)

// TestTargetAllowlistGuard 验证实境写 E2E 守卫绝不凭 --profile test 放行，缺字段/错地址/指向生产一律阻断。
func TestTargetAllowlistGuard(t *testing.T) {
	cfg := config.DefaultConfig()
	testProf := cfg.Profiles["test"]
	prodProf := cfg.Profiles["prod"]

	// 1. nil 夹具必须拒绝
	var nilFix *TargetAllowlistFixture
	if err := nilFix.ValidateAdminWrite(testProf); err == nil {
		t.Fatalf("expected nil fixture to be refused")
	}

	// 2. 指向生产入口必须拒绝
	prodFix := &TargetAllowlistFixture{
		Profile:               "prod",
		AllowedHostOrigin:     config.DefaultProdHostOrigin,
		AllowedServiceBaseURL: config.DefaultProdHostOrigin,
		AllowedProjectID:      "1001",
		AllowedAccountUserID:  "281",
		AllowedEnvironmentID:  "env-prod",
		AllowedPosID:          "pos-1",
		AllowedTestPlayerID:   "p-1",
		AllowedTestItemSlug:   "gold_coin",
	}
	if err := prodFix.ValidateAdminWrite(prodProf); err == nil {
		t.Fatalf("expected prod host write fixture to be refused")
	}

	// 3. 真实模块 API_BASE 不匹配必须拒绝（哪怕 profile 叫 test）
	mismatchTaskFix := &TargetAllowlistFixture{
		Profile:               "test",
		AllowedHostOrigin:     config.DefaultTestHostOrigin,
		AllowedServiceBaseURL: "https://isolated-task-only.peropero.net/api",
		AllowedProjectID:      "1001",
		AllowedAccountUserID:  "281",
	}
	if err := mismatchTaskFix.ValidateReadOnly(testProf, config.TargetLegacyTask); err == nil {
		t.Fatalf("expected mismatched serviceBaseUrl to be refused even when profile=test")
	}

	// 4. 完整匹配的 test Admin 夹具放行
	validAdminFix := &TargetAllowlistFixture{
		Profile:               "test",
		AllowedHostOrigin:     config.DefaultTestHostOrigin,
		AllowedServiceBaseURL: config.DefaultTestHostOrigin,
		AllowedProjectID:      "1001",
		AllowedAccountUserID:  "281",
		AllowedEnvironmentID:  "env-test",
		AllowedPosID:          "pos-test-1",
		AllowedTestPlayerID:   "player-sandbox-1",
		AllowedTestItemSlug:   "gold_coin",
	}
	if err := validAdminFix.ValidateAdminWrite(testProf); err != nil {
		t.Fatalf("expected valid test admin fixture to pass, got %v", err)
	}
}
