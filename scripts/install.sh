#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$PATH:/usr/local/go/bin:/opt/homebrew/bin"

if [[ "$(uname)" != Darwin ]]; then
  echo "This installer is for macOS. On Windows, run scripts/install.ps1." >&2
  exit 1
fi

if [[ ! -x dist/workbench ]]; then
  ./scripts/build.sh
fi
exec ./dist/workbench setup "$@"
