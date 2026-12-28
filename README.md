# perohub-cli

面向 AI Agent（OpenChamber / Claude / Antigravity）与策划、美术、运营同事的 **Perohub** 命令行工具及配套 `perohub-*` Skills。

## 核心特性

- **单一静态二进制（Go）**：跨平台零依赖（macOS / Windows / Linux），冷启动快，内嵌操作注册表与首批 5 个 `perohub-*` Skills。
- **独立 CLI 会话与多账号隔离**：严格消费 `pero-user` 既有 OAuth/续期接口（不改 `pero-user`、宿主 API 不经手令牌），支持本机固定回环回调、远程 OpenChamber 静态回执页与跨机独立会话导出导入；内置 Unix `flock` / Windows `LockFileEx` 并发续期锁与 fail-closed `jti` 防护；多人共享宿主机下未显式指定 `--account` 时拒绝猜测。
- **编译期不可绕过安全门禁**：唯一持有 Bearer 注入的底层传输层封装在 `internal/executor/internal/transport`，`+verb` Shortcut、原子命令与 `api <operationId>` 共享同一注册表与风险管线；取消任意路径裸调；首版硬关闭所有生产后台写操作。
- **核心与扩展业务域**：
  - **美术资源（`assets +list/+info/+pull/+mkdir/+rename/+move/+copy/+trash`）**：区分原件/预览、支持历史版本与快捷方式、无 Bearer 独立下载器、强制上报下载审计与 `100710` 异常预警熔断、SHA-256 `manifest.json` 增量跳过与本地修改保护；目录管理写操作全走 exit 10 预览确认且不发无意义 `Idempotency-Key`。
  - **策划任务（`task +list/+get/+graph`）**：当前只读（生产与测试 Task 共址保护）；自动隔离跨项目 `mine=true` 与项目内 `scope_id + assignee_ids`；剥离 `is_context=true` 祖先节点计数；自动汇总前置阻塞卡点；禁止默认调 `/tasks/user/{id}`。
  - **运营后台（`admin +envs/+player-search/+inventory/+grant`）**：硬关闭一切生产写入；测试服发道具采用 `--dry-run` 预检返回 exit 10 与绑定目标/参数的短期 `confirmToken` → 确认前实时重拉绑定校验未漂移 → 携带锁定 UUID `commandId` 发放并自动读回背包校验增量。
  - **数据中心 / 拍档 / 音乐 / 组织底座**：`data +panels/+datasets/+alerts/+jobs/+ask`、`partner +list/+get/+lists/+comments`、`music +list/+info/+pull`、`hr +directory`、`finance +budgets`、`host +projects/+members/+permissions/+lark-meta`。

## 快速开始

```bash
# 构建、三方 schema-sync 校验、全量契约/AST 测试与跨平台打包
make verify && make dist

# 本机一键安装（macOS / Linux，同时自动同步全部 10 个内置 perohub-* Skills，不覆盖外部技能）
./scripts/install.sh

# Windows PowerShell 一键安装
powershell -ExecutionPolicy Bypass -File .\scripts\install.ps1

# 登录（本机或远程 OpenChamber）
perohub-cli auth login
perohub-cli auth login --remote --no-wait
```

更多指引：
- 策划 / 美术 / 运营速查卡：[docs/quickstart-non-tech.md](docs/quickstart-non-tech.md)
- Phase 0 前置运维核实清单：[docs/phase0-checklist.md](docs/phase0-checklist.md)
- 远程独立静态回执页（符合 `perohub-web` CSP `script-src 'self'`）：[docs/cli-auth/callback.html](docs/cli-auth/callback.html)、[docs/cli-auth/callback.js](docs/cli-auth/callback.js)、[docs/cli-auth/nginx-snippet.conf](docs/cli-auth/nginx-snippet.conf)
