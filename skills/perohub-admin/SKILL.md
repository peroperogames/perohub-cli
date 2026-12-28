---
name: perohub-admin
description: Perohub 游戏运营后台查询与测试服道具发放安全 SOP（MVP v1 硬关闭所有生产写操作）。当运营、策划或测试要查看项目绑定环境、检索玩家、查看玩家背包、或在测试服发放指定道具并核对背包变化时使用。
---

# Perohub 运营后台操作规范（perohub-admin）

> **铁律**：MVP v1 **硬关闭所有 `production == true` 生产环境的写操作**（即使传 `--yes` 也会被执行内核直接拒绝）。当前唯一开放的写闭环是 **测试服发道具（`admin +grant`，服务端亦强制 `testOnly: true`）**。

## 1. 标准安全 SOP（必须按顺序执行）

### 第 1 步：先查绑定环境，明确区分测试服与正式服
```bash
perohub-cli admin +envs --project "项目名"
```
确认目标环境的 `id`、`posId` 且 **`production === false`**。

### 第 2 步：只读检索玩家与当前背包现状
```bash
perohub-cli admin +player-search --project "项目名" --env "测试服" --field displayName --value "测试号"
perohub-cli admin +inventory --project "项目名" --env "测试服" --player-id "<playerId>"
```

### 第 3 步：发起 `--dry-run` 预览（获取绑定当前目标的 `confirmToken`）
```bash
perohub-cli admin +grant \
  --project "项目名" --env "测试服" \
  --player-id "<playerId>" \
  --item "gold_coin" --quantity 100 \
  --reason "验收活动奖励配置" \
  --dry-run
```
该命令返回 **exit 10**，输出目标环境、`posId`、`production: false`、玩家发前背包数量与预计发后数量、`commandId` 和短期 `confirmToken`（5 分钟有效）。

### 第 4 步：向用户展示预览并等待明确同意后执行
经用户明确确认后，仅需执行：
```bash
perohub-cli admin +grant --confirm "<confirmToken>"
```
CLI 会实时重新拉取环境绑定确认未发生漂移，使用锁定的原 `commandId` 发放，并**自动读回最新背包**输出 `verification` 增量核对结果。

## 2. 异常与未知态处置

- **`confirm_target_drifted`**：预览与确认之间环境绑定或参数发生变化，凭据已自动作废，须从第 3 步重新预览。
- **`outcome: "unknown"`**（如 `pos_command_in_progress`、`pos_timeout`、`pos_unavailable` 或网络中断）：
  - **绝不重新生成新 `--dry-run` / 新 UUID 重复发放！**
  - 先用 `perohub-cli admin +inventory` 核对背包是否已到账，或用 `perohub-cli api admin.operation_log.list` 按原 `commandId` 查审计结果。
- **`pos_command_already_applied`**：表示该 `commandId` 此前已在 POS 侧执行成功，CLI 会按成功处理并展示最新背包。
