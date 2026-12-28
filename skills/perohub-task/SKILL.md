---
name: perohub-task
description: Perohub 项目任务排期查询、任务详情查看与前置依赖卡点分析（MVP v1 只读）。当策划、程序或美术要查看某项目或跨项目的待办任务、筛选版本/状态/负责人、或找出被前置任务阻塞的卡点时使用。
---

# Perohub 任务查询与依赖卡点分析（perohub-task）

> 调用前请确保已遵循 `perohub-shared` 规范。**MVP v1 仅开放只读查询，禁止写操作**（注：若生产旧服务 `api.admin.peropero.net/services/perohub/api` 尚未部署 Task 路由而返回 404，可改用 `--profile test` 查询）。

## 1. 高频命令

```bash
# 查看“我在指定项目某版本未完成的任务”（正确方式：项目内 scope_id + 本人 assignee_ids）
perohub-cli task +list --project "项目名" --mine --version "v1.2" --status todo,in-progress

# 查看“我在所有可查看项目负责的任务”（显式跨项目模式，才使用 mine=true）
perohub-cli task +list --all-projects --mine --status todo,in-progress

# 查看指定同事在某项目下的任务（禁止跨项目无权查他人）
perohub-cli task +list --project "项目名" --assignee "张三"

# 查看单个任务完整富文本（description / outcome）与当前 lock_version
perohub-cli task +get --id 12345

# 查看项目任务依赖图并自动列出被未完成前置任务卡住的节点
perohub-cli task +graph --project "项目名"
```

## 2. 必须遵守的协议细节

1. **绝不混用项目内与跨项目语义**：
   - 后端 `mine=true` 会忽略 `scope_id` 与 `group_by`。
   - 用户问“我在某项目的任务”时必须带 `--project <项目> --mine`（CLI 会自动转成 `scope_id` + 本人 `assignee_ids`）；仅在用户明确要求“看我全部项目的任务”时才用 `--all-projects --mine`。
2. **禁止绕路查他人跨项目任务**：不提供也不允许默认调用 `GET /tasks/user/{id}`（该接口跳过项目范围可见性检查）。
3. **准确解读 `is_context` 祖先节点**：
   - 任务树查询会附带仅用于补全父子层级的祖先节点（`is_context=true`）。
   - CLI 已将其分离到 `contextNodes`，汇报任务数量时请以 `matchedCount` / `total` 为准，不要把 `contextNodes` 算作命中任务。
4. **阅读任务正文**：列表（`+list`）与节点图（`+graph`）的 `description` / `outcome` 恒为 `null`，需查看详细说明或交付成果时再调用 `task +get --id <id>`。
5. **依赖卡点分析**：`task +graph` 返回的 `blockedTasks` 已自动汇总所有自身未 `done` 且存在未 `done` 前置任务的卡点列表，可直接用于向策划汇报阻塞链。
