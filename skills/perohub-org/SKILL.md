---
name: perohub-org
description: Perohub 平台级组织信息只读查询（人事花名册、财务预算、飞书文档元信息、通讯录找人）。当用户要查人事花名册、财务预算列表或解析飞书文档标题类型时使用。
---

# Perohub 组织与底座只读查询（perohub-org）

> 调用前请确保已遵循 `perohub-shared` 规范。`hr` 与 `finance` 为平台级模块，无需指定 `--project`。

## 常用命令

```bash
# 人事模块员工花名册（平台级只读）
perohub-cli hr +directory

# 财务模块预算列表（平台级只读）
perohub-cli finance +budgets

# 查询飞书文档或网页的标题与对象类型
perohub-cli host +lark-meta --url "https://example.feishu.cn/docx/..."

# 按姓名检索成员统一十进制 userId
perohub-cli host +members --query "张三"
```
