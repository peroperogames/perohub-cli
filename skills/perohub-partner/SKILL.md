---
name: perohub-partner
description: Perohub 拍档通讯录只读查询（画师/音乐人/KOL/供应商/友商名片、详情、清单与评论）。当用户要查找外部合作方、画师或音乐人名片、查清单或看名片评价时使用。
---

# Perohub 拍档通讯录（perohub-partner）

> 调用前请确保已遵循 `perohub-shared` 规范。注意：当前 `partner` 模块在 `test` 环境已部署，在 `prod` 部署目录中暂未列出，调用前请留意 `--profile`。

## 常用命令

```bash
# 搜索拍档名片（支持关键词、类型、分类与星标筛选）
perohub-cli --profile test partner +list --q "立绘" --type personal --category artist

# 查看个人可见的拍档清单
perohub-cli --profile test partner +lists

# 查看单个名片详情与评论
perohub-cli --profile test partner +get --id 101
perohub-cli --profile test partner +comments --id 101 --page 1 --page-size 20
```

## 安全边界

- `GET /v1/partner/partners/:id/social-stats/sync` 虽为 HTTP GET，但实际会回填并修改数据库，已被注册表显式定级为 `write` 并封锁，不可当作只读查询调用。
