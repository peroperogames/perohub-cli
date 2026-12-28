package assets_e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/config"
	clie2e "github.com/peroperogames/perohub-cli/tests/cli_e2e"
)

func TestAssetsReadOnlyAndControlledPullE2E(t *testing.T) {
	fix, _ := clie2e.RequireFixtureOrSkip(t, config.TargetLegacyCreateHub, false)
	bin := os.Getenv("PEROHUB_CLI_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "..", "bin", "perohub-cli")
	}

	code, _, stderr := clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"assets", "+list", "--project", fix.AllowedProjectID, "--size", "5")
	if code != 0 {
		t.Fatalf("assets +list failed: code=%d stderr=%s", code, stderr)
	}

	if fix.AssetsSampleFileID == "" {
		t.Skip("未配置 assetsSampleFileId，跳过单文件拉取探活（避免批量拉取触发异常下载预警）")
	}
	outDir := t.TempDir()
	code, _, stderr = clie2e.RunCLI(t, bin,
		"--profile", fix.Profile, "--account", fix.AllowedAccountUserID,
		"assets", "+pull", "--id", fix.AssetsSampleFileID, "--out", outDir)
	if code != 0 {
		t.Fatalf("assets +pull sample failed: code=%d stderr=%s", code, stderr)
	}
}
