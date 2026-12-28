# Admin 域 CLI 覆盖清单（coverage.md）

> **生产安全边界**：MVP v1 硬关闭所有 `production == true` 写操作；实境写 E2E 仅允许经 `PEROHUB_E2E_FIXTURE` 锁定测试服专用项目、环境、`posId` 与测试玩家。

| 能力 / 命令 | L1 契约测试 | L3 隔离实境 E2E | 关键边界覆盖说明 |
|---|---|---|---|
| `admin +envs` | 已覆盖（`tests/contract/admin_test.go`） | `TestAdminTestGrantClosedLoopE2E` | 展示 `id`/`label`/`posId`/`production` 标识 |
| `admin +player-search` | 已覆盖（`tests/contract/security_ast_test.go`） | 按需夹具 | 显式标注 `POST` 只读操作 |
| `admin +inventory` | 已覆盖 | `TestAdminTestGrantClosedLoopE2E` | 背包读回校验 |
| `admin +grant` | 已覆盖 | `TestAdminTestGrantClosedLoopE2E` | 生产环境硬拒绝、exit 10 预览与 `confirmToken`、绑定漂移失效、重放拦截、锁定 UUID `commandId`、自动读回背包、`pos_command_already_applied` 与 `pos_command_in_progress`（`outcome=unknown`）映射 |
| 生产后台写操作（二期） | 已封锁（`blockedInV1`） | 禁止 | 待服务端补齐绑定版本 CAS 后按白名单逐项评估 |
