---
name: perohub-data
description: Perohub 数据中心只读查询与自然语言指标问答。当用户要查看项目数据面板、数据集列表、健康告警与问题、计算任务进度，或用自然语言询问游戏运营/留存/收入指标时使用。
---

# Perohub 数据中心查询（perohub-data）

> 调用前请确保已遵循 `perohub-shared` 的登录、多账号与输出契约。

## 常用命令

```bash
# 查看项目共享面板或个人面板
perohub-cli data +panels --project "项目名" --scope project
perohub-cli data +panels --project "项目名" --scope personal

# 查看项目数据集列表
perohub-cli data +datasets --project "项目名"

# 查看健康告警概览与具体问题列表
perohub-cli data +alerts --project "项目名"
perohub-cli data +alerts --project "项目名" --issues --limit 20

# 查看计算任务概览与当前活跃任务
perohub-cli data +jobs --project "项目名"

# 自然语言数据问答（最多 300 字符，只读语义）
perohub-cli data +ask --project "项目名" --question "最近 7 天每日活跃和收入趋势怎么样？"
```

## 注意事项

- `data` 为项目作用域仓内模块，必须提供 `--project`（或已通过 `context use --project` 设置默认项目）。
- `data +ask` 对应 `POST /v1/ask`（只读语义，自动附带 UUID `Idempotency-Key`）；返回 `outcome: "unsupported"` 时请把 `reason` 与推荐可用 `metrics` 清晰转告用户。
