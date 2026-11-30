#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $# -ne 1 || "$1" != /* ]]; then
  echo "Usage: $0 /absolute/path/to/gemini-config.json" >&2
  exit 1
fi
binary="$(dirname "$1")/workbench"
if [[ ! -x "$binary" ]]; then
  binary="./dist/workbench"
fi
exec "$binary" setup --config "$1" --desktop
