package skillassets

import "embed"

// FS 嵌入随 perohub-cli 版本化分发的全部受管业务 Skills。
//go:embed perohub-suite/SKILL.md perohub-shared/SKILL.md perohub-assets/SKILL.md perohub-task/SKILL.md perohub-admin/SKILL.md perohub-data/SKILL.md perohub-partner/SKILL.md perohub-music/SKILL.md perohub-org/SKILL.md perohub-api-explorer/SKILL.md
var FS embed.FS

// ManagedSkillNames 是 perohub-cli skills sync 唯一允许管理的目录清单。
// 绝不触碰独立仓库 perohub-agent-skills 中的 perohub-ui-workflow 或其他外部技能。
var ManagedSkillNames = []string{
	"perohub-suite",
	"perohub-shared",
	"perohub-assets",
	"perohub-task",
	"perohub-admin",
	"perohub-data",
	"perohub-partner",
	"perohub-music",
	"perohub-org",
	"perohub-api-explorer",
}
