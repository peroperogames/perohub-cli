# Perohub CLI 安装指南

以下步骤面向 AI Agent，第 2 步只需用户在浏览器或手机飞书点一次「同意授权」，即可全自动完成登录（无需复制粘贴回执）。

## 第 1 步 安装 CLI 与 Skills

按当前操作系统执行对应的一键安装命令（自动识别架构、下载最新 Release、强制校验 SHA-256、安装到 PATH 并同步全部 10 个内置 `perohub-*` Skills；若本机已装最新版会自动跳过下载）：

**macOS / Linux：**

```shell
curl -fsSL https://raw.githubusercontent.com/peroperogames/perohub-cli/main/scripts/install-remote.sh | bash
```

**Windows (PowerShell)：**

```powershell
irm https://raw.githubusercontent.com/peroperogames/perohub-cli/main/scripts/install-remote.ps1 | iex
```

## 第 2 步 登录（全自动，零复制粘贴）

先确认本机版本 `perohub-cli --version` 不低于 `0.1.4`（旧版会退回手动复制；若低于 `0.1.4`，请重新执行第 1 步一键安装命令完成升级）。

Agent 运行以下命令发起授权（默认连接生产环境；如需登录测试环境请加 `--profile test`）：

```shell
perohub-cli auth login --no-wait
```

1. 将输出中的 `authUrl`（或 `qrText` 二维码）发给用户，请用户在浏览器或手机飞书点击「同意授权」。
2. 若输出中 `"relayEnabled": true`，Agent 直接运行（支持后台任务的工具可直接放后台等待）：
   ```shell
   perohub-cli auth login --wait
   ```
   用户在飞书点完同意后，回调页会自动端到端加密回传授权码并直接关闭或返回 Perohub 首页，CLI 在 1~2 秒内自动完成换票登录，无需用户复制粘贴任何内容。
3. 若输出中 `"relayEnabled": false`，先检查返回中的 `relayFallbackReason` 并确认网络/版本后重试；仅当自动回传确实不可用时，才让用户复制页面上的 `phcode_...` 一次性回执，由 Agent 通过 stdin 完成换票（严禁复制浏览器 localStorage 里的 JWT）：
   ```shell
   printf '%s' '<用户发回的 phcode_... 回执>' | perohub-cli auth login --complete-stdin
   ```

## 第 3 步 验证

```shell
perohub-cli auth status
perohub-cli whoami
```

确认输出 `"ok": true` 且返回用户的 `displayName` 与 `userId` 即安装完成。

## 第 4 步（可选）设置默认项目

```shell
perohub-cli host +projects
perohub-cli context use --project "<你的项目名>"
```

更多常用操作示例见 [策划 / 美术 / 运营 一页速查卡](https://github.com/peroperogames/perohub-cli/blob/main/docs/quickstart.md)。
