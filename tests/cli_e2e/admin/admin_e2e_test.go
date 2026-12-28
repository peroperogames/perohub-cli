package admin_e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/config"
	"github.com/peroperogames/perohub-cli/internal/output"
	clie2e "github.com/peroperogames/perohub-cli/tests/cli_e2e"
)

// TestAdminTestGrantClosedLoopE2E 仅在通过 Target Allowlist Fixture 全部测试服指纹断言时执行：
// 查环境（确认 production==false 且 posId 匹配）-> 预览（exit 10）-> 显式确认发放 -> 读回背包核对。
func TestAdminTestGrantClosedLoopE2E(t *testing.T) {
	fix, _ := clie2e.RequireFixtureOrSkip(t, config.TargetAdmin, true)
	bin := os.Getenv("PEROHUB_CLI_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "..", "bin", "perohub-cli")
	}

	// 1. 核对绑定环境确为非生产且 posId 与允许清单一致
	code, stdout, stderr := clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"admin", "+envs", "--project", fix.AllowedProjectID)
	if code != 0 {
		t.Fatalf("admin +envs failed: code=%d stderr=%s", code, stderr)
	}
	var envsEnv struct {
		Data struct {
			Environments []struct {
				ID         string `json:"id"`
				PosID      string `json:"posId"`
				Production bool   `json:"production"`
			} `json:"environments"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &envsEnv); err != nil {
		t.Fatal(err)
	}
	matched := false
	for _, e := range envsEnv.Data.Environments {
		if e.ID == fix.AllowedEnvironmentID {
			if e.Production {
				t.Fatalf("ABORT: allowlist environment %s reports production=true!", e.ID)
			}
			if e.PosID != fix.AllowedPosID {
				t.Fatalf("ABORT: posId mismatch (actual=%s, allowlist=%s)", e.PosID, fix.AllowedPosID)
			}
			matched = true
		}
	}
	if !matched {
		t.Skipf("目标环境 %s 未绑定在项目 %s 中，跳过写 E2E", fix.AllowedEnvironmentID, fix.AllowedProjectID)
	}

	// 2. 预览（exit 10 + confirmToken）
	code, _, stderr = clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"admin", "+grant",
		"--project", fix.AllowedProjectID,
		"--env", fix.AllowedEnvironmentID,
		"--player-id", fix.AllowedTestPlayerID,
		"--item", fix.AllowedTestItemSlug,
		"--quantity", "1",
		"--reason", "perohub-cli L3 测试服验收闭环",
		"--dry-run")
	if code != output.ExitConfirmation {
		t.Fatalf("expected exit 10 preview, got code=%d stderr=%s", code, stderr)
	}
	var errEnv struct {
		Error struct {
			ConfirmToken string `json:"confirmToken"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &errEnv); err != nil || errEnv.Error.ConfirmToken == "" {
		t.Fatalf("missing confirmToken: %s", stderr)
	}

	// 3. 确认发放并自动读回背包验证
	code, _, stderr = clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"admin", "+grant", "--confirm", errEnv.Error.ConfirmToken)
	if code != 0 {
		t.Fatalf("admin +grant confirm failed: code=%d stderr=%s", code, stderr)
	}
}
