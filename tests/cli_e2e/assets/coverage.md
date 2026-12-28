# Assets 域 CLI 覆盖清单（coverage.md）

| 能力 / 命令 | L1 契约测试 | L2 受控实境探活 | 关键边界覆盖说明 |
|---|---|---|---|
| `assets +list` | 已覆盖 | `TestAssetsReadOnlyAndControlledPullE2E` | 项目名解析、目录归属校验、页码一致性 |
| `assets +info` | 已覆盖 | 待夹具启用 | 详情、历史版本清单、快捷方式 |
| `assets +pull` | 已覆盖（`tests/contract/assets_test.go`） | `TestAssetsReadOnlyAndControlledPullE2E`（限 1~2 小文件夹具） | 原件/预览区分、历史版本、快捷方式解析、增量跳过不上报审计、本地修改保护、路径穿越/符号链接拦截、下载中断清理、`100710` 预警熔断、无 Bearer 下载与零签名 URL 泄漏 |
