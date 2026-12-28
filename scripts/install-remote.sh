#!/usr/bin/env bash
set -euo pipefail

# Perohub CLI 远端一键安装脚本（macOS / Linux）
# 默认从公开 GitHub Releases 下载最新稳定版并强制校验 SHA-256，安装后自动同步内置 perohub-* Skills。
#
# 可选环境变量：
#   PEROHUB_CLI_VERSION   指定版本标签（例如 v0.1.2）；留空自动拉取最新版
#   PEROHUB_CLI_BASE_URL  自定义镜像/CDN 基地址（如阿里云 OSS/CDN，末尾不含 /；留空使用 GitHub Releases）
#   PEROHUB_CLI_REPO      GitHub 仓库（默认 peroperogames/perohub-cli）
#   PEROHUB_INSTALL_DIR   目标安装目录（默认优先 /usr/local/bin，无写权限时回退 ~/.local/bin）
#   PEROHUB_CLI_FORCE     设为 1 时即使本机已是目标版本仍强制重装
#   PEROHUB_SKIP_SKILLS   设为 1 时跳过 skills sync

TMP_DIR=""
cleanup() {
  if [ -n "${TMP_DIR:-}" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT

require_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "缺少必需命令: $1，请先安装后重试。" >&2
    exit 1
  fi
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print tolower($1)}'
  else
    echo "缺少 sha256sum 或 shasum，无法校验安装包完整性。" >&2
    exit 1
  fi
}

resolve_latest_tag() {
  local repo="$1"
  local base_url="$2"
  local tag=""

  if [ -n "$base_url" ]; then
    tag="$(curl -fsSL --connect-timeout 20 --retry 3 "${base_url%/}/latest.txt" | tr -d '[:space:]')"
  else
    local effective_url
    effective_url="$(curl -fsSLI --connect-timeout 20 --retry 3 -o /dev/null -w '%{url_effective}' "https://github.com/${repo}/releases/latest")"
    tag="${effective_url##*/}"
  fi

  if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?$ ]]; then
    echo "无法解析有效发布版本标签（得到: ${tag:-<empty>}）" >&2
    exit 1
  fi
  printf '%s' "$tag"
}

main() {
  require_cmd curl
  require_cmd tar

  local os arch repo base_url tag version install_dir
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "$os" in
    darwin|linux) ;;
    *) echo "暂不支持的操作系统: $os（Windows 请使用 scripts/install-remote.ps1）" >&2; exit 1 ;;
  esac

  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) echo "不支持的 CPU 架构: $arch" >&2; exit 1 ;;
  esac

  repo="${PEROHUB_CLI_REPO:-peroperogames/perohub-cli}"
  base_url="${PEROHUB_CLI_BASE_URL:-}"
  base_url="${base_url%/}"

  if [ -n "${PEROHUB_CLI_VERSION:-}" ]; then
    tag="$PEROHUB_CLI_VERSION"
    [[ "$tag" == v* ]] || tag="v${tag}"
  else
    tag="$(resolve_latest_tag "$repo" "$base_url")"
  fi
  version="${tag#v}"

  if [ -n "${PEROHUB_INSTALL_DIR:-}" ]; then
    install_dir="$PEROHUB_INSTALL_DIR"
    mkdir -p "$install_dir"
  else
    install_dir="/usr/local/bin"
    if [ ! -d "$install_dir" ] || [ ! -w "$install_dir" ]; then
      install_dir="$HOME/.local/bin"
      mkdir -p "$install_dir"
    fi
  fi

  local target_bin="${install_dir}/perohub-cli"
  local existing_bin=""
  if [ -x "$target_bin" ]; then
    existing_bin="$target_bin"
  elif [ -z "${PEROHUB_INSTALL_DIR:-}" ] && command -v perohub-cli >/dev/null 2>&1; then
    existing_bin="$(command -v perohub-cli)"
  fi

  if [ "${PEROHUB_CLI_FORCE:-0}" != "1" ] && [ -n "$existing_bin" ]; then
    local current_ver
    current_ver="$("$existing_bin" --version 2>/dev/null || true)"
    if [ "$current_ver" = "perohub-cli version ${version}" ]; then
      echo "已安装最新 Perohub CLI（${current_ver}，路径: ${existing_bin}），跳过重复下载。"
      if [ "${PEROHUB_SKIP_SKILLS:-0}" != "1" ]; then
        "$existing_bin" skills sync
      fi
      echo "完成！运行 'perohub-cli auth login'（终端交互）或 'perohub-cli auth login --no-wait'（AI Agent 两步授权）开始使用。"
      return 0
    fi
  fi

  local archive_name="perohub-cli-${tag}-${os}-${arch}.tar.gz"
  local download_base
  if [ -n "$base_url" ]; then
    download_base="${base_url}/releases/${tag}"
  else
    download_base="https://github.com/${repo}/releases/download/${tag}"
  fi

  TMP_DIR="$(mktemp -d)"

  echo "正在下载 Perohub CLI ${tag}（${os}/${arch}）..."
  curl -fsSL --connect-timeout 20 --retry 3 -o "${TMP_DIR}/${archive_name}" "${download_base}/${archive_name}"
  curl -fsSL --connect-timeout 20 --retry 3 -o "${TMP_DIR}/SHA256SUMS.txt" "${download_base}/SHA256SUMS.txt"

  local expected_sha actual_sha
  expected_sha="$(awk -v f="$archive_name" '$2 == f || $2 == ("*" f) { print tolower($1); exit }' "${TMP_DIR}/SHA256SUMS.txt")"
  if [[ ! "$expected_sha" =~ ^[0-9a-f]{64}$ ]]; then
    echo "SHA256SUMS.txt 中未找到 ${archive_name} 的有效校验值。" >&2
    exit 1
  fi
  actual_sha="$(sha256_file "${TMP_DIR}/${archive_name}")"
  if [ "$actual_sha" != "$expected_sha" ]; then
    echo "安装包 SHA-256 校验失败！预期: ${expected_sha}，实际: ${actual_sha}" >&2
    exit 1
  fi
  echo "SHA-256 校验通过（${actual_sha:0:12}...）。"

  tar -xzf "${TMP_DIR}/${archive_name}" -C "$TMP_DIR"
  local extracted_bin="${TMP_DIR}/perohub-cli-${tag}-${os}-${arch}/perohub-cli"
  if [ ! -f "$extracted_bin" ]; then
    echo "解压后未找到二进制文件: ${extracted_bin}" >&2
    exit 1
  fi

  install -m 0755 "$extracted_bin" "$target_bin"
  echo "已安装 perohub-cli 到 ${target_bin}"
  "$target_bin" --version

  if [ "${PEROHUB_SKIP_SKILLS:-0}" != "1" ]; then
    "$target_bin" skills sync
  fi

  case ":${PATH}:" in
    *":${install_dir}:"*) ;;
    *)
      echo "提示：${install_dir} 尚未加入当前 PATH，请将以下行加入 ~/.zshrc 或 ~/.bashrc："
      echo "  export PATH=\"${install_dir}:\$PATH\""
      ;;
  esac

  echo "完成！运行 'perohub-cli auth login'（终端交互）或 'perohub-cli auth login --no-wait'（AI Agent 两步授权）开始使用。"
}

main "$@"
