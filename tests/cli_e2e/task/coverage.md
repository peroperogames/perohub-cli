# Task 域 CLI 覆盖清单（coverage.md）

> **隔离说明**：2026-12-28 实测生产与测试 Task 共用 `https://api.admin.dev.peropero.net/services/perohub/api`。MVP v1 仅开放只读查询，严禁向共享地址执行任何写验收。

| 能力 / 命令 | L1 契约测试 | L2 只读实境探活 | 关键边界覆盖说明 |
|---|---|---|---|
| `task +list` | 已覆盖（`tests/contract/task_test.go`） | `TestTaskReadOnlyE2E` | `--project --mine` 自动转 `scope_id + assignee_ids`（不发 `mine=true`）；`--all-projects --mine` 跨项目模式；禁用 `/tasks/user/{id}`；剥离 `is_context=true` 统计 |
| `task +get` | 已覆盖 | 按需夹具 | 完整富文本、`lock_version`、HTTP 200 业务错误、`TASK_CONFLICT` 冲突码、旧服务 401 底座复核 `module_server_refused` |
| `task +graph` | 已覆盖 | `TestTaskReadOnlyE2E` | 节点图与前置未完成阻塞卡点自动汇总 |
| Task 写入（二期） | 已封锁（`blockedInV1`） | 禁止在共享库运行 | 待拆分独立测试 `TASK_API_BASE` 或建立专用沙盒项目后开放；不可逆日报/评分永久禁走共享库 E2E |
