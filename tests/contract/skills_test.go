package contract_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peroperogames/perohub-cli/internal/output"
	skillassets "github.com/peroperogames/perohub-cli/skills"
)

func TestSkillsSyncPreservesExternalSkills(t *testing.T) {
	skillsDir := t.TempDir()
	// 预先模拟独立 UI 技能仓的 perohub-ui-workflow 以及 lark-shared
	uiSkillPath := filepath.Join(skillsDir, "perohub-ui-workflow", "SKILL.md")
	larkSkillPath := filepath.Join(skillsDir, "lark-shared", "SKILL.md")
	writeRawFile(t, uiSkillPath, []byte("# external UI skill - DO NOT TOUCH"))
	writeRawFile(t, larkSkillPath, []byte("# external lark skill - DO NOT TOUCH"))

	env := setupTestEnv(t, "http://127.0.0.1:1", "http://127.0.0.1:1", "http://127.0.0.1:1", "http://127.0.0.1:1")
	code, stdout, stderr := env.runCLI("", "skills", "sync", "--dir", skillsDir)
	if code != output.ExitOK {
		t.Fatalf("skills sync failed: code=%d stderr=%s", code, stderr)
	}

	// 验证首批 5 个受管技能均已安装
	for _, name := range skillassets.ManagedSkillNames {
		p := filepath.Join(skillsDir, name, "SKILL.md")
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected managed skill %s installed at %s: %v", name, p, err)
		}
	}

	// 验证外部技能纹丝未动
	gotUI, err := os.ReadFile(uiSkillPath)
	if err != nil || string(gotUI) != "# external UI skill - DO NOT TOUCH" {
		t.Fatalf("external perohub-ui-workflow was modified or removed!")
	}
	gotLark, err := os.ReadFile(larkSkillPath)
	if err != nil || string(gotLark) != "# external lark skill - DO NOT TOUCH" {
		t.Fatalf("external lark-shared was modified or removed!")
	}

	// 二次同步应全部命中 unchanged
	code, stdout, stderr = env.runCLI("", "skills", "sync", "--dir", skillsDir)
	if code != output.ExitOK {
		t.Fatalf("second sync failed: code=%d stderr=%s", code, stderr)
	}
	data := decodeMap(t, stdout)["data"].(map[string]any)
	unchanged := data["unchanged"].([]any)
	if len(unchanged) != len(skillassets.ManagedSkillNames) {
		t.Fatalf("expected all %d skills unchanged on 2nd sync, got %+v", len(skillassets.ManagedSkillNames), data)
	}
}
