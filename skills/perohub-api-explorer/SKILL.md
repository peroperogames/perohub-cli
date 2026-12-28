---
name: perohub-api-explorer
description: Perohub CLI 注册表自省与已登记原子操作调用指南。当现有 Shortcut (+verb) 未覆盖某项已登记接口，需要用 schema 查精确参数与风险等级并通过 api <operationId> 安全调用时使用。
---

# Perohub 注册操作探索器（perohub-api-explorer）

> 调用优先级：**Shortcut (`+<verb>`) > 已登记原子命令 > `perohub-cli api <operationId>`**。本 CLI 永久禁止任意 URL / 路径裸调，所有 `api` 调用均受同一注册表与风险门禁保护。

## 标准探索步骤

1. **列出某业务域全部已登记操作与风险等级**：
   ```bash
   perohub-cli schema --domain admin --format table
   perohub-cli schema --format table
   ```
2. **查看目标操作的精确参数 Schema、权限要求与幂等模式**：
   ```bash
   perohub-cli schema admin.operation_log.list
   ```
3. **通过 `api <operationId>` 安全调用**：
   ```bash
   # GET 查询示例（查询后台操作审计日志以核对 unknown 状态写操作）
   perohub-cli api admin.operation_log.list --query operation=economy.deposit --query count=20

   # POST 只读示例（stdin 传入 JSON 请求体）
   echo '{"start":0,"count":10}' | perohub-cli api admin.players.search \
     --param projectId=1001 --param environmentId=env-test --data @-
   ```

## 硬性护栏

- 未在 `perohub-cli schema` 中登记的操作或任意路径（如 `/v1/...`）一律拒绝执行。
- `blocked-v1` 操作（如生产写操作、Task 写入、Partner 社媒同步写库）会直接被执行内核拒绝（exit 4）。
- 需要确认的写操作务必先 `--dry-run`（exit 10），向用户展示 `preview` 并获得明确同意后再传 `--confirm <confirmToken>`。
