#!/usr/bin/env bash

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 优先复用项目内置或本机已安装的 Node.js 20。
for node_dir in \
  "$ROOT_DIR/packages/mac/妙搭部署平台.app/Contents/Resources/runtime/node/bin" \
  "$HOME/.local/share/miaoda/node20/bin" \
  "/opt/homebrew/opt/node@20/bin" \
  "/usr/local/opt/node@20/bin"; do
  # 找到有效运行环境后加入命令搜索路径。
  if [[ -x "$node_dir/node" ]] && [[ "$("$node_dir/node" -p 'process.versions.node.split(".")[0]')" == 20 ]]; then
    export PATH="$node_dir:$PATH"
    break
  fi
done

# 启动前确认使用 Node.js 20。
if ! command -v node >/dev/null 2>&1 || [[ "$(node -p 'process.versions.node.split(".")[0]')" != 20 ]]; then
  echo "错误：请安装 Node.js 20 并将 node、npm 加入 PATH。" >&2
  exit 1
fi

# 仅使用本机飞书 CLI 已保存的登录凭据。
unset LARKSUITE_CLI_USER_ACCESS_TOKEN LARKSUITE_CLI_APP_ID LARKSUITE_CLI_BRAND

# 复用现有后台重启、端口清理和日志输出流程。
exec bash "$ROOT_DIR/scripts/dev.sh" restart
