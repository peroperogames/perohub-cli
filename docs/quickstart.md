# Perohub CLI 策划 / 美术 / 运营 一页速查卡

> 直接用自然语言告诉你的 AI Agent 即可（安装 Skills 后 Agent 会自动调用对应命令）；如需在终端手敲，也可直接复制下方命令（加 `--format table` 可查看清爽表格）。

## 1. 下载安装与首次准备（只需 1 分钟）

从 [GitHub Releases](https://github.com/peroperogames/perohub-cli/releases/latest) 下载对应系统的压缩包并解压：

- **macOS / Linux**：在解压目录执行 `./scripts/install.sh`（自动安装 `perohub-cli` 并同步全部 10 个 `perohub-*` Skills，不会覆盖其他技能）
- **Windows**：在解压目录执行 `powershell -ExecutionPolicy Bypass -File .\scripts\install.ps1`

安装完成后执行首次登录与默认项目设置：

```bash
# 本机电脑一键登录（浏览器点“同意授权”后自动完成登录，无需复制粘贴）
perohub-cli auth login

# 如需手动重新同步 Perohub Agent Skills
perohub-cli skills sync

# 设置默认项目，后续不用每次敲项目名
perohub-cli context use --project "你的项目名"
```

> **在远程 Codex / OpenChamber 使用时**：在对话里让 Agent 运行 `perohub-cli auth login --no-wait` 并发给你授权链接，你在浏览器或手机飞书点一下「同意授权」后，Agent 运行 `perohub-cli auth login --wait` 即可自动完成登录（无需复制回执；仅在自动回传降级时才需粘贴 `phcode_...`，**严禁**复制浏览器 localStorage 里的 Token）。

## 2. 粘贴任意 Perohub 链接直接识别

```bash
perohub-cli inspect --url "把浏览器里的 Perohub 链接粘在这里"
```

## 3. 美术高频：浏览、搜索、上传与批量增量拉取素材

```bash
# 查看项目目录树或列出最新 PSD / PNG
perohub-cli assets +tree --project "Muse Dash 2" --depth 3 --format table
perohub-cli assets +list --project "Muse Dash 2" --ext psd,png --format table

# 按关键词搜索作品/目录，或传入参考图以图搜图
perohub-cli assets +search --project "Muse Dash 2" --keyword "立绘" --format table
perohub-cli assets +search --image ./ref.png --format table

# 先预览拉取清单（不真正下载）
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets --dry-run

# 正式拉取（已下载且未变的文件自动跳过；如果你在本地改过图，默认拒绝覆盖保护你的心血）
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets

# 只拉预览图，或拉指定历史版本
perohub-cli assets +pull --id 12345 --variant preview --out ./previews
perohub-cli assets +pull --id 12345 --version 1735000000 --out ./history

# 新建目录 / 重命名 / 直传单个文件（所有写操作均先 --dry-run 预览并拿到确认码，核对后再 --confirm）
perohub-cli assets +mkdir --project "Muse Dash 2" --name "v1.2新角色" --dry-run
perohub-cli assets +mkdir --confirm "phcfm_刚才返回的确认码"

perohub-cli assets +rename --dir-id 8801 --name "v1.2角色立绘_终稿" --dry-run
perohub-cli assets +rename --confirm "phcfm_刚才返回的确认码"

perohub-cli assets +upload-single --file ./hero.png --dry-run
perohub-cli assets +upload-single --confirm "phcfm_刚才返回的确认码"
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
