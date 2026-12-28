#!/usr/bin/env bash
set -euo pipefail

# Perohub CLI 一键安装脚本（macOS / Linux）
# 查找顺序：
# 1. 若显式指定 PEROHUB_CLI_SRC，则严格使用该路径（不存在时直接报错，不回退）
# 2. Release 解压目录布局：优先同级 ./perohub-cli
# 3. 源码仓库布局：在 bin/perohub-cli 与 dist/perohub-cli-<os>-<arch> 中选择最新构建产物

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构: $ARCH" >&2; exit 1 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
DIST_BIN="$REPO_ROOT/dist/perohub-cli-${OS}-${ARCH}"
LOCAL_BIN="$REPO_ROOT/bin/perohub-cli"
RELEASE_BIN="$REPO_ROOT/perohub-cli"

if [ -n "${PEROHUB_CLI_SRC:-}" ]; then
  SRC="$PEROHUB_CLI_SRC"
  if [ ! -f "$SRC" ]; then
    echo "指定的 PEROHUB_CLI_SRC 不存在: $SRC" >&2
    exit 1
  fi
elif [ -f "$RELEASE_BIN" ]; then
  SRC="$RELEASE_BIN"
elif [ -f "$LOCAL_BIN" ] && [ -f "$DIST_BIN" ]; then
  if [ "$LOCAL_BIN" -nt "$DIST_BIN" ]; then
    SRC="$LOCAL_BIN"
  else
    SRC="$DIST_BIN"
  fi
elif [ -f "$LOCAL_BIN" ]; then
  SRC="$LOCAL_BIN"
elif [ -f "$DIST_BIN" ]; then
  SRC="$DIST_BIN"
else
  echo "未找到可安装的 perohub-cli 二进制（已检查: $RELEASE_BIN, $LOCAL_BIN, $DIST_BIN）" >&2
  echo "请先执行 make build / make dist，或通过 PEROHUB_CLI_SRC 指定二进制路径。" >&2
  exit 1
fi

INSTALL_DIR="${PEROHUB_INSTALL_DIR:-/usr/local/bin}"
if [ ! -w "$INSTALL_DIR" ] 2>/dev/null; then
  INSTALL_DIR="$HOME/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi

install -m 0755 "$SRC" "$INSTALL_DIR/perohub-cli"
echo "已安装 perohub-cli 到 $INSTALL_DIR/perohub-cli（来源: $SRC）"
"$INSTALL_DIR/perohub-cli" --version

if [ "${PEROHUB_SKIP_SKILLS:-0}" != "1" ]; then
  "$INSTALL_DIR/perohub-cli" skills sync
fi

echo "完成！运行 'perohub-cli auth login'（终端交互）或 'perohub-cli auth login --no-wait'（OpenChamber / Agent 两步授权）开始使用。"
