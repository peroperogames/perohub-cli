package task_e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/config"
	clie2e "github.com/peroperogames/perohub-cli/tests/cli_e2e"
)

// TestTaskReadOnlyE2E 仅执行只读任务查询与节点图检查（严禁在共址 Task 地址执行写测试）。
func TestTaskReadOnlyE2E(t *testing.T) {
	fix, _ := clie2e.RequireFixtureOrSkip(t, config.TargetLegacyTask, false)
	bin := os.Getenv("PEROHUB_CLI_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "..", "bin", "perohub-cli")
	}

	code, _, stderr := clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"task", "+list", "--project", fix.AllowedProjectID, "--mine", "--page-size", "10")
	if code != 0 {
		t.Fatalf("task +list failed: code=%d stderr=%s", code, stderr)
	}

	code, _, stderr = clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"task", "+graph", "--project", fix.AllowedProjectID)
	if code != 0 {
		t.Fatalf("task +graph failed: code=%d stderr=%s", code, stderr)
	}
}
