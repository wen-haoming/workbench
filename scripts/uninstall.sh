#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
binary="$HOME/.local/share/workbench/workbench"
if [[ ! -x "$binary" ]]; then
  binary="./dist/workbench"
fi
exec "$binary" uninstall "$@"
