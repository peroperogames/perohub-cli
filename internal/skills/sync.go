package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	skillassets "github.com/peroperogames/perohub-cli/skills"
)

const ManagedMarkerFile = ".perohub-cli-skills-manifest.json"

// SyncManifest 记录 perohub-cli 自身同步的技能清单与校验和，确保绝不误删/覆盖外部技能（如 perohub-ui-workflow）。
type SyncManifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	ManagedBy     string            `json:"managedBy"`
	UpdatedAt     string            `json:"updatedAt"`
	Skills        map[string]string `json:"skills"` // skillName -> sha256(SKILL.md)
}

// SyncResult 是 perohub-cli skills sync 的输出摘要。
type SyncResult struct {
	TargetDir string   `json:"targetDir"`
	Installed []string `json:"installed"`
	Unchanged []string `json:"unchanged"`
	Preserved []string `json:"preservedExternalSkills,omitempty"`
	DryRun    bool     `json:"dryRun"`
}

// DefaultTargetDir 返回默认技能安装目录（~/.agents/skills）。
func DefaultTargetDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agents", "skills"), nil
}

// Sync 将内置的 5 个 perohub-* Skills 同步到 targetDir，仅写入受管清单目录，保留所有外部技能不动。
func Sync(targetDir string, dryRun bool) (*SyncResult, error) {
	if strings.TrimSpace(targetDir) == "" {
		var err error
		targetDir, err = DefaultTargetDir()
		if err != nil {
			return nil, err
		}
	}
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return nil, err
	}

	managedSet := map[string]bool{}
	for _, name := range skillassets.ManagedSkillNames {
		managedSet[name] = true
	}

	// 列出目录中保留的外部技能（如 perohub-ui-workflow、lark-*），证明不会触碰它们
	var preserved []string
	if entries, rErr := os.ReadDir(absDir); rErr == nil {
		for _, e := range entries {
			if e.IsDir() && !managedSet[e.Name()] {
				preserved = append(preserved, e.Name())
			}
		}
	}

	res := &SyncResult{
		TargetDir: absDir,
		Preserved: preserved,
		DryRun:    dryRun,
	}
	manifest := SyncManifest{
		SchemaVersion: 1,
		ManagedBy:     "perohub-cli",
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
		Skills:        map[string]string{},
	}

	for _, name := range skillassets.ManagedSkillNames {
		srcPath := name + "/SKILL.md"
		content, err := fs.ReadFile(skillassets.FS, srcPath)
		if err != nil {
			return nil, fmt.Errorf("读取内置技能 %s 失败: %w", srcPath, err)
		}
		sum := sha256.Sum256(content)
		hexSum := hex.EncodeToString(sum[:])
		manifest.Skills[name] = hexSum

		dstDir := filepath.Join(absDir, name)
		dstFile := filepath.Join(dstDir, "SKILL.md")
		existing, eErr := os.ReadFile(dstFile)
		if eErr == nil && sha256Hex(existing) == hexSum {
			res.Unchanged = append(res.Unchanged, name)
			continue
		}
		if !dryRun {
			if err := os.MkdirAll(dstDir, 0o755); err != nil {
				return nil, err
			}
			if err := atomicWrite(dstFile, content, 0o644); err != nil {
				return nil, err
			}
		}
		res.Installed = append(res.Installed, name)
	}

	if !dryRun {
		if err := os.MkdirAll(absDir, 0o755); err != nil {
			return nil, err
		}
		raw, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return nil, err
		}
		raw = append(raw, '\n')
		if err := atomicWrite(filepath.Join(absDir, ManagedMarkerFile), raw, 0o644); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".skill-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
