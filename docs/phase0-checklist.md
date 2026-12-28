# Phase 0 前置只读核实与运行条件清单

> 最近核实日期：2026-12-28（对应 `perohub` 生产 `v0.0.653` 与 `perohub-cli` `v0.1.1`）。

在启用线上实境登录与 L2/L3 实境验收前，逐项跟踪以下运行条件：

- [x] **1. 现有 Perohub 飞书应用（`cli_a3d1f4db45fa500e`）OAuth 回调白名单核实**
  - `perohub-cli` 复用与 Perohub 完全相同的飞书应用，本机与远程统一走独立静态回执页（不使用 `127.0.0.1` 本地回环回调，无需在飞书额外登记本地端口）：
    - [x] `https://test-perohub.peropero.net/cli-auth/callback`（测试环境静态回执页，已实境登录验证通过）
    - [x] `https://perohub.peropero.net/cli-auth/callback`（生产环境静态回执页，已实境登录验证通过）
- [x] **2. 在 `perohub-web` 静态挂载独立回执页 `/cli-auth/callback`（不改动现有 `/auth/callback`）**
  - 已通过 `peroperogames/perohub` PR #681 落地并上线至测试环境（`v0.0.652`）与生产环境（`v0.0.653`）。
  - 实测返回 HTTP 200、`Cache-Control: no-store`、`Referrer-Policy: no-referrer`，外置 `/cli-auth/callback.js` 满足 `script-src 'self'` CSP 策略，nginx 关闭 `access_log` 防记录 code，不经手 `perohub-api` 与 `pero-user`。
- [x] **3. 线上实况只读探活（使用授权验收账号）**
  - [x] 已在 `test` 与 `prod` 执行 `perohub-cli config discover`，核对 `pero_user_url`、已部署模块列表与仓外 `API_BASE`。
  - [x] 已实测验证测试服 CreateHub CDN（`perohub-eo.peropero.net`，命中 `peropero.net` 白名单）无 Bearer 直连下载、下载审计上报及二次增量跳过。
  - [ ] **生产身份切流跟进（外部运维过渡项）**：2026-12-28 实测 `perohub.peropero.net/api/auth/config` 的 `pero_user_url` 仍处于过渡配置（指向 `https://api.admin.dev.peropero.net/user`）。为确保 `--profile prod` 开箱即可调用 CreateHub/Music，`perohub-cli` 默认 `prod` 配置已暂将 `legacy-createhub` / `legacy-music` 统一对齐到 `https://api.admin.dev.peropero.net/services/perohub/api`（与当前 `pero-user` 同源，并发出 `shared_endpoint_colocation` 提示）。待生产 `pero-user` 正式切流至 `https://api.admin.peropero.net/user` 后，须重跑 `perohub-cli config discover --profile prod --pin` 并回归生产 CreateHub 链路。
- [ ] **4. 实境验收夹具（Target Allowlist Fixture）**
  - [x] L2 只读探活与测试服小文件拉取已实测通过（未触发异常下载预警）。
  - [ ] L3 实境写 E2E（Admin 测试服发道具 / CreateHub 沙盒目录写闭环）：须通过 `PEROHUB_E2E_FIXTURE` 锁定已核实隔离的 `allowedHostOrigin`（`https://test-perohub.peropero.net`）、`allowedServiceBaseURL`、`allowedProjectId`、`allowedAccountUserId`、`allowedEnvironmentId`（核实 `production == false`）、`allowedPosId`、`allowedTestPlayerId` 后执行。
- [ ] **5. 二期 Task 写入前置隔离核查**
  - 2026-12-28 已核实生产与测试 Task 的 `env.js` 均指向 `https://api.admin.dev.peropero.net/services/perohub/api`（CLI 已保持 Task 只读并发出 `shared_endpoint_colocation` 告警）。
  - 在开放任何 Task 写命令或实境写 E2E 前，须先核实该地址数据隔离方案（拆分独立测试 `TASK_API_BASE` 或建立仅验收账号可见的专用沙盒项目）；不可逆个人数据（日报/评分）永久禁止在共享库跑 E2E。
- [x] **6. `tools/schema-sync` 源码接入与 CI 校验**
  - 已接入本机 `make verify`（三方比对 `/opt/perohub`、`perohub-server-legacy` 与 `catalog.json`）及 GitHub Actions `ci.yml` / `release.yml`（独立自检模式）。
