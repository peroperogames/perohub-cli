---
name: perohub-shared
description: Perohub CLI 必读底座规范：认证登录（独立静态回执页 / 跨机独立会话导入）、共享宿主机多账号隔离、prod/test 环境共址意识、统一 JSON 输出与退出码、exit 10 预览确认门禁、URL 解析与严禁 Token/签名 URL 泄露规则。调用任何 perohub-cli 命令前必须遵守本规范。
---

# Perohub CLI 底座契约（perohub-shared）

## 1. 认证与独立会话红线

- **绝对禁止复用浏览器 Token**：`pero-user` 会轮换 `jti`，宽限期（60s）外携带旧 `jti` 发送任意普通业务请求都会触发整条会话吊销（把浏览器与 CLI 一起踢下线）。
- **本机终端一键全自动登录**：运行 `perohub-cli auth login`，浏览器打开飞书授权并点击同意后，`/cli-auth/callback` 通过 Web Crypto P-256 ECDH + AES-256-GCM 自动端到端加密回传一次性授权码并直接关闭或返回 Perohub 首页，终端 1~2 秒内自动完成登录（无需复制粘贴，也无需监听本地端口）。
- **Codex / OpenChamber / AI Agent 全自动登录**：
  1. 先确认 `perohub-cli --version` 为 `>= 0.1.4`（旧版无自动中转，会要求用户复制回执；若过旧先重跑一键安装脚本升级），然后运行 `perohub-cli auth login --no-wait`（兼容 `--remote --no-wait`），将 `authUrl`（或二维码）发给用户。
  2. 当返回 `"relayEnabled": true` 时，直接启动 `perohub-cli auth login --wait`（支持后台任务时放后台监听；同步对话中在用户点完授权后运行），即可自动完成登录，**无需用户复制回执**。
  3. 若返回 `"relayEnabled": false`，先查看 `relayFallbackReason`（如超时/网络故障可重试一次）并确认 CLI 版本；仅当自动回传确实不可用时，才将用户提供的 `phcode_...` 经 stdin 提交给 `perohub-cli auth login --complete-stdin`。
  4. 技术同事亦可用 `perohub-cli auth handoff-export` 签发全新独立会话后经 stdin 管道导入远端 `perohub-cli auth import --stdin`。
- **共享宿主机多账号隔离**：在多人共享的 OpenChamber 服务器上，如凭据目录存在多个账号，CLI 会 fail-closed 拒绝猜测（`ambiguous_account`）。务必显式传 `--account <id>` / `PEROHUB_ACCOUNT`，或通过 `--credential-dir` / `PEROHUB_CREDENTIAL_DIR` 隔离个人目录。
- **零泄漏原则**：绝不把 JWT 令牌、飞书 `code` 或带签名参数的下载 URL 写入对话回复、命令参数、日志或项目代码。

## 2. 环境与共址意识（重要）

- `--profile` 仅表示 Perohub 宿主入口（`prod` / `test` / `local`），**不代表底层旧模块天然隔离**：
  - `prod` 指向正式身份服务（`https://api.admin.peropero.net/user`）及正式旧模块网关（`https://api.admin.peropero.net/services/perohub/api`），`test` 指向开发实例（`api.admin.dev.peropero.net`）；两者已按环境分离。
  - 若某环境下输出信封 `warnings` 出现 `shared_endpoint_colocation`，必须提醒用户当前模块与其他环境共址，切勿凭 `--profile test` 放行写测试。
- 刷新端点配置请用 `perohub-cli config discover --profile <name>`（只静态解析 `export const API_BASE` 声明，绝不执行远端 JS）；地址发生漂移时须人工核对后再追加 `--pin`。

## 3. 统一输出契约与退出码

- `perohub-cli` 默认始终输出结构化 JSON（stdout 为成功信封，stderr 为失败信封），不随 TTY 自动切换。
- **判定成败**：只看 `ok === true` 与退出码 `0`，**不要**依赖旧服务的 `code === 0` 或解析中文提示语。
- **必须检查 `warnings` 数组**：即使 `ok === true`，也可能包含 `create_download_anomaly`（100710 下载预警）或 `pos_command_already_applied` 等重要业务提醒。
- **退出码速查**：
  - `0`：成功
  - `1`：通用 / 上游 / 冲突 / 写结果未知（`outcome: "unknown"`）
  - `2`：参数或 Schema 校验失败
  - `3`：未登录、凭据失效或共享宿主机多账号歧义（引导重新登录或指定 `--account`）
  - `4`：权限不足、生产写入被硬封锁或旧服务 `module_server_refused`
  - `10`：**高风险/测试服写操作确认门禁（`confirmation_required`）**

## 4. `exit 10` 预览确认与未知态协议

- 遇到 `exit 10` 时：
  1. 向用户清晰展示 `error.preview` 中的目标项目、环境、`posId`、`production` 标识、参数变更与发前快照；
  2. **等待用户明确口头同意后**，再使用返回的短期 `confirmToken`（5 分钟内有效）执行 `--confirm <confirmToken>`；
  3. 若目标绑定在确认前发生漂移，CLI 会自动作废凭据（`confirm_target_drifted`），须重新预览。
- 写操作若返回 `outcome: "unknown"`（如 `pos_command_in_progress`、`pos_timeout`、网络中断）：
  - **绝对禁止自动换新 UUID 重试！**
  - 保留报错中的 `commandId`，通过 `perohub-cli api admin.operation_log.list` 或读回目标现状核对实际结果。

## 5. 常用底座命令与防漂移原则

- 命令优先级：**Shortcut (`+<verb>`) > 已注册原子命令 > `perohub-cli api <operationId>`**。
- `perohub-cli api` 仅允许调用已登记在安全注册表中的 `<operationId>`（调用前可用 `perohub-cli schema <operationId>` 查参数与风险等级），不存在任意路径裸调。
- 免记 ID：先用 `perohub-cli context use --project "<项目名>"` 设定默认项目；用 `perohub-cli host +members --query "<姓名>"` 获取十进制统一 `userId`（绝不可用飞书 `ou_` 开头 ID）。
