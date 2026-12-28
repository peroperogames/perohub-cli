# Perohub CLI 策划 / 美术 / 运营 一页速查卡

> 直接用自然语言告诉你的 AI Agent 即可（安装 Skills 后 Agent 会自动调用对应命令）；如需在终端手敲，也可直接复制下方命令（加 `--format table` 可查看清爽表格）。

## 1. 首次准备（只需 1 分钟）

```bash
# 同步 Perohub Agent Skills（不会覆盖其他技能）
perohub-cli skills sync

# 本机电脑登录（会打开浏览器用飞书授权，建立独立 CLI 会话）
perohub-cli auth login

# 设置默认项目，后续不用每次敲项目名
perohub-cli context use --project "你的项目名"
```

> **在远程 OpenChamber 使用时**：在对话里让 Agent 运行 `perohub-cli auth login --remote --no-wait`，扫码或点开授权链接，将独立回执页里的一次性回执提交给 Agent 即可（**不要**复制浏览器 localStorage 里的 Token，否则会和浏览器互相踢下线）。

## 2. 粘贴任意 Perohub 链接直接识别

```bash
perohub-cli inspect --url "把浏览器里的 Perohub 链接粘在这里"
```

## 3. 美术高频：批量增量拉取素材原件

```bash
# 先看目录里有哪些最新 PSD / PNG
perohub-cli assets +list --project "Muse Dash 2" --ext psd,png --format table

# 先预览拉取清单（不真正下载）
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets --dry-run

# 正式拉取（已下载且未变的文件自动跳过；如果你在本地改过图，默认拒绝覆盖保护你的心血）
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets

# 只拉预览图，或拉指定历史版本
perohub-cli assets +pull --id 12345 --variant preview --out ./previews
perohub-cli assets +pull --id 12345 --version 1735000000 --out ./history
```

## 4. 策划高频：看排期与前置阻塞卡点

```bash
# 看我在指定项目某版本还有哪些未完成任务
perohub-cli task +list --project "Muse Dash 2" --mine --version "v1.2" --status todo,in-progress --format table

# 看我在全部可查看项目负责的任务
perohub-cli task +list --all-projects --mine --status todo,in-progress --format table

# 看项目里哪些任务被前置任务卡住了
perohub-cli task +graph --project "Muse Dash 2" --format table

# 看单个任务的完整说明与成果附件
perohub-cli task +get --id 12345
```

## 5. 运营 / 测试高频：测试服查玩家与发道具

```bash
# 第 1 步：确认测试服环境名称（首版硬禁止一切正式服写操作）
perohub-cli admin +envs --project "Muse Dash 2" --format table

# 第 2 步：搜索玩家并查看当前背包
perohub-cli admin +player-search --project "Muse Dash 2" --env "测试服" --field displayName --value "测试玩家"
perohub-cli admin +inventory --project "Muse Dash 2" --env "测试服" --player-id "10001" --format table

# 第 3 步：预览发道具（查看发前/发后预计数量，获得 5 分钟有效确认码）
perohub-cli admin +grant --project "Muse Dash 2" --env "测试服" \
  --player-id "10001" --item "gold_coin" --quantity 100 \
  --reason "验收活动奖励配置" --dry-run

# 第 4 步：核对无误后确认发放（自动读回背包验证到账）
perohub-cli admin +grant --confirm "phcfm_刚才返回的确认码"
```
