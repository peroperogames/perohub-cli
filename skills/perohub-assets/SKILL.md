---
name: perohub-assets
description: Perohub 美术与策划资源（CreateHub / 未来新 Resource）检索、版本查看与本地批量增量拉取。当用户要找素材、看 PSD/PNG/Spine/视频版本历史、或把目录/单个作品安全拉取到本地工程目录时使用。
---

# Perohub 资源检索与安全拉取（perohub-assets）

> 调用前请确保已遵循 `perohub-shared` 的登录、多账号与输出契约。

## 1. 高频命令

```bash
# 查看项目或指定目录的资源列表（支持递归与扩展名过滤）
perohub-cli assets +list --project "Muse Dash 2" --recursive --ext psd,png

# 查看单个作品详情、历史版本与快捷方式
perohub-cli assets +info --id 12345 --shortcuts

# 先 --dry-run 预览即将拉取的文件清单与目标路径
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets --dry-run

# 正式增量拉取最新原件（未改动文件自动按 SHA-256 跳过且不重复上报下载审计）
perohub-cli assets +pull --project "Muse Dash 2" --dir-id 8801 --ext psd --out ./art-assets

# 拉取指定历史版本或仅拉预览图
perohub-cli assets +pull --id 12345 --version 1735000000 --variant original --out ./art-assets
perohub-cli assets +pull --id 12345 --variant preview --out ./art-previews

# 目录树、关键词搜索、以图搜图、标签、评分与回收站
perohub-cli assets +tree --project "Muse Dash 2" --depth 3
perohub-cli assets +search --keyword "主角立绘" --kind file
perohub-cli assets +search --image ./ref.png
perohub-cli assets +tags --project "Muse Dash 2"
perohub-cli assets +scores --id 12345
perohub-cli assets +recycle-bin --project "Muse Dash 2"

# 目录管理、回收站恢复与单文件上传（全部强制走 --dry-run exit 10 预览 -> 用户同意后 --confirm 执行）
perohub-cli assets +mkdir --project "Muse Dash 2" --parent-id 8801 --name "v1.3_立绘" --dry-run
perohub-cli assets +rename --dir-id 8802 --name "v1.3_角色立绘" --dry-run
perohub-cli assets +move --dir-id 8802 --target-dir-id 8805 --dry-run
perohub-cli assets +copy --dir-id 8802 --target-dir-id 8805 --mode structure --dry-run
perohub-cli assets +trash --id 12345 --type file --dry-run
perohub-cli assets +restore --id 9001 --dry-run
perohub-cli assets +upload-single --file ./hero.psd --type 1 --dry-run
# 经用户确认后执行：
perohub-cli assets +mkdir --confirm "<confirmToken>"

# 全量 CreateHub 197 条接口自省与原子调用（支持 JSON 与 --form / --file multipart）
perohub-cli schema --domain assets --format table
perohub-cli api create.artist.list --query page=1 --query size=20
perohub-cli api create.search_artwork_by_image --file image=./ref.png
```

> 注意：CreateHub 写接口不消费 `Idempotency-Key`；如执行过程中遇网络超时，请先用 `assets +list` 刷新核对远端状态，不要盲目重复提交。

## 2. 必须遵守的业务与安全规则

1. **原件 vs 预览**：原件（`--variant original`）拉取 `files[].url`，预览（`--variant preview`）拉取 `sample_url`；不要混用。
2. **强制下载审计与 `100710` 熔断**：
   - CLI 会为每一个**实际下载**的文件自动上报 `POST /v1/create/notify/send_file_download_and_export`，增量跳过项不上报。
   - 若响应 `warnings` 出现 `create_download_anomaly`（业务码 `100710`）或 `data.anomalyTripped === true`，说明当日/本周下载量触发异常预警，CLI 已自动中止剩余批次。**立即停止继续拉取**，向用户汇报 `records` 中已完成和已中止的文件清单。
3. **本地修改保护与路径安全**：
   - 始终显式传入 `--out <目录>`；所有文件原子落盘在该目录内，自动拒绝路径穿越、符号链接逃逸与同名冲突。
   - 若目标文件已被美术/策划在本地修改（SHA-256 与 `manifest.json` 不一致）或未被 `manifest.json` 托管，CLI 默认拒绝覆盖（`local_file_modified` / `untracked_file_exists`）。**未经用户明确许可，严禁自行加 `--force` 覆盖本地修改！**
4. **校验与隐私**：
   - 拉取完成后可读取 `<out>/manifest.json` 获取每个文件的 `relativePath`、`versionTs`、`sha256`、`checksumSource`（`local_computed` 或 `remote_md5_verified`）。
   - 下载走独立无 Bearer 通道，日志与 manifest 中绝不记录签名 URL。
5. **快捷方式处理**：遇到 CreateHub 快捷方式，`+pull` 会自动解析到真实作品 ID 并校验归属后下载。
6. **严禁永久删除资源（硬关闭）**：CLI 已在执行内核硬关闭所有不可逆资源永久删除接口（`create.recycle_bin.delete_file`、`create.directory.delete`、`create.layered.delete`、`create.attachment.remove`，即使走 `api` 命令也会返回 `exit 4 / blocked_in_v1`）。如需移除文件或目录，只能使用可恢复的移入回收站命令 `perohub-cli assets +trash`（并须经 `exit 10` 用户确认）。
