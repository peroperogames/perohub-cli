# Phase 0 前置只读核实与运行条件清单

在启用线上实境登录与 L2/L3 实境验收前，请逐项核实并打勾确认：

- [ ] **1. 在现有 Perohub 飞书应用（`cli_a3d1f4db45fa500e`）补登记 OAuth 回调白名单**
  - `perohub-cli` 复用与 Perohub 完全相同的飞书应用，无需新建应用；只需在飞书开放平台该应用的「安全设置 → 重定向 URL」补登记以下回调地址：
    - `http://127.0.0.1:18923/callback`（本机工作站回环主路径；如需自定义端口可用 `--redirect-uri` 或 `config pin --cli-redirect-uri`）
    - `https://perohub.peropero.net/cli-auth/callback`（生产远程静态回执页，`prod` 默认值）
    - `https://test-perohub.peropero.net/cli-auth/callback`（测试远程静态回执页，`test` 默认值）
    - （可选）`http://localhost:18923/callback`
- [ ] **2. 在 `perohub-web` 静态挂载独立回执页 `/cli-auth/callback`（不改动现有 `/auth/callback`）**
  - 将 `docs/cli-auth/callback.html` 与 `docs/cli-auth/callback.js` 放入 `/opt/perohub/host/web/public/cli-auth/`（外置脚本完全满足 `host/nginx/security-headers.conf` 的 `script-src 'self'` CSP 策略，无内联脚本）。
  - 按 `docs/cli-auth/nginx-snippet.conf` 在 `host/nginx/default.conf` 增加 `location = /cli-auth/callback`（关闭 `access_log` 防记录 code，带 `no-referrer` 与 `no-store`，不经手 `perohub-api` 与 `pero-user`）。
- [ ] **3. 线上实况只读探活（使用专用授权验收账号）**
  - 执行 `perohub-cli config discover --profile test` 与 `perohub-cli config discover --profile prod`，核对 `pero_user_url`、已部署模块列表与各仓外 `API_BASE`。
  - 验证 CreateHub 返回文件 CDN URL 的实际下载条件（确认 `allowedDownloadHosts` 包含真实 CDN 域名，且无 Bearer 直连返回 HTTP 200）。
  - 验证当前线上 `pero-user` 实例 `/v1/oauth/renew` 与 `/v1/oauth/logout` 实况。
  - 核对生产/测试旧 `perohub-server` 当前实际部署分支与已注册路由（`prod` vs `develop` 差异）。
- [ ] **4. 锁定实境验收夹具（Target Allowlist Fixture）**
  - L2 只读探活：准备专用验收账号 `allowedAccountUserId` 与 1~2 个小文件 CreateHub 夹具（避免触发异常下载预警卡片）。
  - L3 实境写 E2E（Admin 测试服发道具）：通过 `PEROHUB_E2E_FIXTURE` 锁定 `allowedHostOrigin`（`https://test-perohub.peropero.net`）、`allowedServiceBaseURL`、`allowedProjectId`、`allowedAccountUserId`、`allowedEnvironmentId`（核实 `production == false`）、`allowedPosId`、`allowedTestPlayerId`。
- [ ] **5. 二期 Task 写入前置隔离核查**
  - 2026-12-28 已核实生产与测试 Task 的 `env.js` 均指向 `https://api.admin.dev.peropero.net/services/perohub/api`。
  - 在开放任何 Task 写命令或实境写 E2E 前，须先核实该地址数据隔离方案（拆分独立测试 `TASK_API_BASE` 或建立仅验收账号可见的专用沙盒项目）；不可逆个人数据（日报/评分）永久禁止在共享库跑 E2E。
- [ ] **6. `tools/schema-sync` 源码接入**
  - 确认本机与 CI 只读拉取最新 GitLab `perohub-server` 仓库路径并定期执行 `go run ./tools/schema-sync --perohub-repo <path> --legacy-repo <path>`。
