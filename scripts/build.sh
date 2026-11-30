#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="$PATH:/usr/local/go/bin:/opt/homebrew/bin"

if ! command -v go >/dev/null 2>&1; then
  echo "未找到 Go 编译器，请先安装 Go 1.24+。" >&2
  exit 1
fi

mkdir -p dist

# Native macOS build with cgo (Accessibility, CoreGraphics, ScreenCaptureKit)
if [[ "$(uname -s)" == "Darwin" ]]; then
  echo "Building darwin/arm64 (cgo) -> dist/workbench-darwin-arm64"
  CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/workbench-darwin-arm64 ./cmd/tether
  echo "Building darwin/amd64 (cgo) -> dist/workbench-darwin-amd64"
  CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/workbench-darwin-amd64 ./cmd/tether
  if command -v lipo >/dev/null 2>&1; then
    echo "Creating Universal2 macOS binary -> dist/workbench-darwin-universal"
    lipo -create -output dist/workbench-darwin-universal dist/workbench-darwin-arm64 dist/workbench-darwin-amd64
    cp -f dist/workbench-darwin-universal dist/workbench
  else
    cp -f "dist/workbench-darwin-$(uname -m | sed 's/x86_64/amd64/')" dist/workbench
  fi
  chmod +x dist/workbench
fi

# Cross-compile Windows targets (cgo disabled)
for arch in amd64 arm64; do
  echo "Building windows/$arch -> dist/workbench-windows-$arch.exe"
  CGO_ENABLED=0 GOOS=windows GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "dist/workbench-windows-$arch.exe" ./cmd/tether
done

echo "Done. Built binaries:"
ls -lh dist/workbench*
