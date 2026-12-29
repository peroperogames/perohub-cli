---
name: perohub-suite
description: Perohub 聚合能力路由入口：当用户提到 Perohub、拉取或管理美术/策划资源（CreateHub）、查看项目任务与依赖卡点（Task）、查询测试服玩家背包或发放测试服道具（Admin）、查数据中心面板/指标问答（Data）、查拍档通讯录（Partner）、查 MusicHub 曲库、查人事/财务或飞书文档元信息，或贴入 perohub.peropero.net / test-perohub.peropero.net 链接时使用。
---

# Perohub 能力聚合路由（perohub-suite）

当用户提出与 Perohub 相关的请求时，按以下顺序渐进加载，避免将无关命令塞入上下文：

1. **必读底座**：先阅读 `perohub-shared`，遵守登录隔离、环境共址意识、统一 JSON 信封判定（`ok == true`）、`warnings` 处理与 `exit 10` 确认门禁。
2. **识别链接**：若用户贴入任意 Perohub 网页链接，先运行：
   ```bash
   perohub-cli inspect --url "<链接>"
   ```
   按解析出的 `module`、`projectId`、`recommendedProfile` 路由到对应子技能。
3. **按业务意图路由到子技能**：

| 用户自然语言意图 | 路由目标技能 | 常用命令 |
|---|---|---|
| 拉取美术原件/PSD/Spine/预览图、查目录作品与版本、新建/重命名/移动/复制/移入回收站 | `perohub-assets` | `assets +list/+info/+pull`、`+mkdir/+rename/+move/+copy/+trash` |
| 查自己在某项目或跨项目的任务、看前置依赖卡点、看任务详情 | `perohub-task` | `task +list`、`task +get`、`task +graph` |
| 查运营后台绑定环境、搜测试服玩家、查背包、测试服发道具并核对 | `perohub-admin` | `admin +envs`、`admin +player-search`、`admin +inventory`、`admin +grant` |
| 查数据中心面板、数据集、健康告警、计算任务或自然语言问数据指标 | `perohub-data` | `data +panels/+datasets/+alerts/+jobs/+ask` |
| 查外部画师/音乐人/KOL/供应商拍档名片、清单与评论 | `perohub-partner` | `partner +list/+get/+lists/+comments` |
| 查 MusicHub 曲库列表、曲目详情或拉取音源/封面/歌词 | `perohub-music` | `music +list/+info/+pull` |
| 查人事花名册、财务预算、通讯录找人、飞书文档标题类型 | `perohub-org` | `hr +directory`、`finance +budgets`、`host +lark-meta/+members` |
| 探索已登记接口 Schema 或调用原子操作 | `perohub-api-explorer` | `schema [operationId]`、`api <operationId>` |
| 登录、切换账号/默认项目、查权限、发现配置 | `perohub-shared` | `auth`、`whoami`、`context`、`host +projects/+permissions`、`config discover` |

## 明确安全边界

- **Assets / CreateHub 域**：硬关闭所有不可逆资源永久删除接口（清空回收站、直接硬删目录、删除分层视差素材、删除作品附件）；仅保留可恢复的移入回收站（`assets +trash`）与恢复（`assets +restore`），且写操作均须经 `exit 10` 确认。
- **Task 域**：MVP v1 保持只读，待正式旧服务完整部署 Task 且建立隔离沙盒测试项目后再开放写入。
- **Admin 域**：硬关闭一切生产环境写操作（`production == true`），仅开放只读查询与测试服发道具（`admin +grant`）完整闭环。
- **非 UI 开发规范**：如用户要开发 Perohub 前端组件或 `@peroperogames/ui`，请使用独立仓库中的 `perohub-ui-workflow`，不要与本套业务操作技能混淆。
