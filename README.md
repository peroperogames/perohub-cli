# perohub-cli

面向 AI Agent（Codex / Claude / Antigravity）与策划、美术、运营同事的 **Perohub** 命令行工具及配套 `perohub-*` Skills。

## 核心特性

- **单一静态二进制（Go）**：跨平台零依赖（macOS / Windows / Linux），冷启动快，内嵌 234 条操作注册表（含 CreateHub 全量 197 接口）与 10 个 `perohub-*` Skills。
- **独立 CLI 会话与多账号隔离**：严格消费 `pero-user` 既有 OAuth/续期接口（不改 `pero-user`、宿主 API 不换码不碰令牌），本机与远程统一走 `<hostOrigin>/cli-auth/callback` + P-256 端到端加密短时中转槽实现点同意即全自动登录（零复制粘贴，不可用时自动降级手动回执），并支持跨机独立会话导出导入；内置 Unix `flock` / Windows `LockFileEx` 并发续期锁与 fail-closed `jti` 防护；多人共享宿主机下未显式指定 `--account` 时拒绝猜测。
- **编译期不可绕过安全门禁**：唯一持有 Bearer 注入的底层传输层封装在 `internal/executor/internal/transport`，`+verb` Shortcut、原子命令与 `api <operationId>` 共享同一注册表与风险管线；禁止任意路径裸调；首版硬关闭所有生产后台写操作。
- **核心与扩展业务域**：
  - **美术资源（`assets +list/+info/+pull/+search/+tree/+upload-single/+mkdir/+rename/+move/+copy/+trash/+restore/+recycle-bin/+scores/+tags`）**：覆盖 CreateHub 197 条接口并在执行内核**硬关闭所有不可逆资源永久删除接口**（`recycle_bin.delete_file` / `directory.delete` / `layered.delete` / `attachment.remove`），仅保留可恢复的回收站移入与恢复；区分原件/预览、支持历史版本与快捷方式、无 Bearer 独立下载器、强制上报下载审计与 `100710` 异常预警熔断、SHA-256 `manifest.json` 增量跳过与本地修改保护；上传与目录管理写操作全走 `exit 10` 预览确认（`+upload-single` 绑定文件 SHA-256），且不向旧服务发送无意义 `Idempotency-Key`。
  - **策划任务（`task +list/+get/+graph`）**：当前只读（生产与测试 Task 共址保护）；自动隔离跨项目 `mine=true` 与项目内 `scope_id + assignee_ids`；剥离 `is_context=true` 祖先节点计数；自动汇总前置阻塞卡点；禁止默认调 `/tasks/user/{id}`。
  - **运营后台（`admin +envs/+player-search/+inventory/+grant`）**：硬关闭一切生产写入；测试服发道具采用 `--dry-run` 预检返回 `exit 10` 与绑定目标/参数的短期 `confirmToken` → 确认前实时重拉绑定校验未漂移 → 携带锁定 UUID `commandId` 发放并自动读回背包校验增量。
  - **数据中心 / 拍档 / 音乐 / 组织底座**：`data +panels/+datasets/+alerts/+jobs/+ask`、`partner +list/+get/+lists/+comments`、`music +list/+info/+pull`、`hr +directory`、`finance +budgets`、`host +projects/+members/+permissions/+lark-meta`。

## 快速开始

### 1. 一句话让 AI Agent 自动安装（推荐）

直接把下面这句话发给你的 AI Agent（Codex / Claude / Antigravity 等）：

> 帮我安装 Perohub CLI：https://raw.githubusercontent.com/peroperogames/perohub-cli/main/docs/install.md

也可以直接在终端一行安装（自动拉取最新 Release、校验 SHA-256 并同步全部 10 个 `perohub-*` Skills）：

- **macOS / Linux**：
  ```bash
  curl -fsSL https://raw.githubusercontent.com/peroperogames/perohub-cli/main/scripts/install-remote.sh | bash
  ```
- **Windows (PowerShell)**：
  ```powershell
  irm https://raw.githubusercontent.com/peroperogames/perohub-cli/main/scripts/install-remote.ps1 | iex
  ```

### 2. 手动下载 Release 压缩包

从 [GitHub Releases](https://github.com/peroperogames/perohub-cli/releases/latest) 下载对应平台压缩包（完整性校验见同页 `SHA256SUMS.txt`），解压后执行 `./scripts/install.sh`（macOS / Linux）或 `powershell -ExecutionPolicy Bypass -File .\scripts\install.ps1`（Windows）。

### 3. 从源码构建与安装（开发者）

```bash
# 校验 schema-sync、运行全量 -race 测试并构建当前平台二进制（bin/perohub-cli）
make verify

# 或交叉编译全平台产物（dist/）
make dist VERSION=0.1.3

# 安装最新构建的二进制并同步 10 个内置 perohub-* Skills
./scripts/install.sh
```

### 4. 登录使用

```bash
# 本机终端一键全自动登录（浏览器点击同意授权后自动完成，无需复制粘贴）
perohub-cli auth login

# 远程 Codex / AI Agent 全自动登录（第 1 步输出授权链接，第 2 步 --wait 自动等待授权完成）
perohub-cli auth login --no-wait
perohub-cli auth login --wait
```

更多指引：
- AI Agent 极简安装指南：[docs/install.md](docs/install.md)
- 策划 / 美术 / 运营速查卡：[docs/quickstart.md](docs/quickstart.md)
- Phase 0 前置运维核实清单：[docs/phase0-checklist.md](docs/phase0-checklist.md)
- 远程独立静态回执页（符合 `perohub-web` CSP `script-src 'self'`）：[docs/cli-auth/callback.html](docs/cli-auth/callback.html)、[docs/cli-auth/callback.js](docs/cli-auth/callback.js)、[docs/cli-auth/nginx-snippet.conf](docs/cli-auth/nginx-snippet.conf)
