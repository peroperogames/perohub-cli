# Phase 0 前置只读核实与运行条件清单

> 最近核实日期：2026-12-28（对应 `perohub` 生产 `v0.0.653` 与 `perohub-cli` `v0.1.1`）。

在启用线上实境登录与 L2/L3 实境验收前，逐项跟踪以下运行条件：

- [ ] **1. 现有 Perohub 飞书应用（`cli_a3d1f4db45fa500e`）OAuth 回调白名单核实**
  - `perohub-cli` 复用与 Perohub 完全相同的飞书应用，无需新建应用：
    - [x] `https://test-perohub.peropero.net/cli-auth/callback`（测试远程静态回执页，已实境登录验证通过）
    - [x] `https://perohub.peropero.net/cli-auth/callback`（生产远程静态回执页，已实境登录验证通过）
    - [ ] `http://127.0.0.1:18923/callback`（本机工作站回环主路径；待在 macOS / Windows 实机验证并在飞书开放平台确认已登记；如需自定义端口可用 `--redirect-uri` 或 `config pin --cli-redirect-uri`）
    - [ ] （可选）`http://localhost:18923/callback`
- [x] **2. 在 `perohub-web` 静态挂载独立回执页 `/cli-auth/callback`（不改动现有 `/auth/callback`）**
  - 已通过 `peroperogames/perohub` PR #681 落地并上线至测试环境（`v0.0.652`）与生产环境（`v0.0.653`）。
  - 实测返回 HTTP 200、`Cache-Control: no-store`、`Referrer-Policy: no-referrer`，外置 `/cli-auth/callback.js` 满足 `script-src 'self'` CSP 策略，nginx 关闭 `access_log` 防记录 code，不经手 `perohub-api` 与 `pero-user`。
- [x] **3. 线上实况只读探活（使用授权验收账号）**
  - [x] 已在 `test` 与 `prod` 执行 `perohub-cli config discover`，核对 `pero_user_url`、已部署模块列表与仓外 `API_BASE`。
  - [x] 已实测验证测试服 CreateHub CDN（`perohub-eo.peropero.net`，命中 `peropero.net` 白名单）无 Bearer 直连下载、下载审计上报及二次增量跳过。
  - [ ] **生产身份切流跟进（外部运维阻塞项）**：2026-12-28 实测 `perohub.peropero.net/api/auth/config` 的 `pero_user_url` 仍处于过渡配置（指向 `https://api.admin.dev.peropero.net/user`），因此生产 `prod` 登录获得的 dev JWT 访问生产 CreateHub（`https://api.admin.peropero.net/services/perohub/api`）会返回 HTTP 401（CLI 已通过 `module_server_refused` 保护不误清本地凭证）。待生产 `pero-user` 切流后，须重跑 `perohub-cli config discover --profile prod --pin` 并回归生产 CreateHub 只读链路。
- [ ] **4. 实境验收夹具（Target Allowlist Fixture）**
  - [x] L2 只读探活与测试服小文件拉取已实测通过（未触发异常下载预警）。
  - [ ] L3 实境写 E2E（Admin 测试服发道具 / CreateHub 沙盒目录写闭环）：须通过 `PEROHUB_E2E_FIXTURE` 锁定已核实隔离的 `allowedHostOrigin`（`https://test-perohub.peropero.net`）、`allowedServiceBaseURL`、`allowedProjectId`、`allowedAccountUserId`、`allowedEnvironmentId`（核实 `production == false`）、`allowedPosId`、`allowedTestPlayerId` 后执行。
- [ ] **5. 二期 Task 写入前置隔离核查**
  - 2026-12-28 已核实生产与测试 Task 的 `env.js` 均指向 `https://api.admin.dev.peropero.net/services/perohub/api`（CLI 已保持 Task 只读并发出 `shared_endpoint_colocation` 告警）。
  - 在开放任何 Task 写命令或实境写 E2E 前，须先核实该地址数据隔离方案（拆分独立测试 `TASK_API_BASE` 或建立仅验收账号可见的专用沙盒项目）；不可逆个人数据（日报/评分）永久禁止在共享库跑 E2E。
- [x] **6. `tools/schema-sync` 源码接入与 CI 校验**
  - 已接入本机 `make verify`（三方比对 `/opt/perohub`、`perohub-server-legacy` 与 `catalog.json`）及 GitHub Actions `ci.yml` / `release.yml`（独立自检模式）。
