#!/usr/bin/env bash
set -euo pipefail

# Perohub CLI 一键安装脚本（macOS / Linux）
# 默认从当前仓库 dist/ 或 bin/ 安装，也可通过 PEROHUB_CLI_SRC 指定已下载二进制路径。

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构: $ARCH" >&2; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SRC="${PEROHUB_CLI_SRC:-$REPO_ROOT/dist/perohub-cli-${OS}-${ARCH}}"
if [ ! -f "$SRC" ] && [ -f "$REPO_ROOT/perohub-cli" ]; then
  SRC="$REPO_ROOT/perohub-cli"
fi
if [ ! -f "$SRC" ] && [ -f "$REPO_ROOT/bin/perohub-cli" ]; then
  SRC="$REPO_ROOT/bin/perohub-cli"
fi
if [ ! -f "$SRC" ]; then
  echo "未找到可安装的 perohub-cli 二进制（尝试路径: $SRC）" >&2
  echo "请先执行 make dist 或通过 PEROHUB_CLI_SRC 指定二进制路径。" >&2
  exit 1
fi

INSTALL_DIR="${PEROHUB_INSTALL_DIR:-/usr/local/bin}"
if [ ! -w "$INSTALL_DIR" ] 2>/dev/null; then
  INSTALL_DIR="$HOME/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi

install -m 0755 "$SRC" "$INSTALL_DIR/perohub-cli"
echo "已安装 perohub-cli 到 $INSTALL_DIR/perohub-cli"

if [ "${PEROHUB_SKIP_SKILLS:-0}" != "1" ]; then
  "$INSTALL_DIR/perohub-cli" skills sync
fi

echo "完成！运行 'perohub-cli auth login'（本机）或 'perohub-cli auth login --remote --no-wait'（远程）开始使用。"
