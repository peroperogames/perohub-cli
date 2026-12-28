# Perohub CLI 安装指南

以下步骤面向 AI Agent，第 2 步需要用户在浏览器中点击确认飞书授权并返回一次性回执。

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

## 第 2 步 登录（建立独立 CLI 会话）

Agent 运行以下命令，提取输出中的 `authUrl`（或 `qrText` 二维码）发给用户（如需登录测试环境请加 `--profile test`）：

```shell
perohub-cli auth login --no-wait
```

用户在浏览器或手机飞书完成授权后，静态回执页（`/cli-auth/callback`）会生成一次性回执（以 `phcode_` 开头）。请用户点击「一键复制一次性回执」并粘贴发回给 Agent。

> 安全红线：严禁让用户复制浏览器 localStorage 里的 JWT，否则会与网页端互相踢下线。

收到用户的 `phcode_...` 回执后，Agent 通过标准输入完成换票（避免在命令历史或进程参数中留痕）：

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
