---
name: perohub-music
description: Perohub MusicHub 曲目检索、详情查看与音源/封面/歌词安全拉取。当用户要找曲库歌曲、查音乐待办或收藏、或把某首歌的音源、封面、歌词安全拉取到本地目录时使用。
---

# Perohub MusicHub 曲库查询与素材拉取（perohub-music）

> 调用前请确保已遵循 `perohub-shared` 规范。

## 常用命令

```bash
# 查询曲目列表（支持目录、全部、收藏、待办与字段搜索）
perohub-cli music +list --all --page 1 --size 20
perohub-cli music +list --favorites
perohub-cli music +list --todo 1

# 查看单首曲目详情
perohub-cli music +info --id 5001

# 安全拉取音源 / 封面 / 歌词到本地目录（无 Bearer 下载 + SHA-256 manifest 增量跳过）
perohub-cli music +pull --id 5001 --kind source --out ./music-assets --dry-run
perohub-cli music +pull --id 5001 --kind all --out ./music-assets
```

## 安全边界

- 所有文件拉取走独立无 Bearer 通道与可信域名白名单，自动校验路径安全与本地修改保护，manifest 中绝不记录签名 URL。
