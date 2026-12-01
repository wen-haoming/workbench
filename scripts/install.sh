#!/bin/sh
set -eu

REPO="wen-haoming/workbench"
INSTALL_DIR="${WORKBENCH_INSTALL_DIR:-$HOME/.local/share/workbench}"
VERSION="${WORKBENCH_VERSION:-latest}"

OS="$(uname -s)"
ARCH="$(uname -m)"

case "$OS" in
  Darwin)
    ASSET="workbench-darwin-universal"
    ;;
  *)
    echo "Unsupported OS for install.sh: $OS" >&2
    echo "For Windows, download workbench-windows-amd64.exe or workbench-windows-arm64.exe from:" >&2
    echo "  https://github.com/$REPO/releases" >&2
    exit 1
    ;;
esac

if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/$REPO/releases/latest/download"
else
  BASE_URL="https://github.com/$REPO/releases/download/$VERSION"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading $ASSET from $BASE_URL..."
curl -fsSL "$BASE_URL/$ASSET" -o "$TMP_DIR/workbench"

if curl -fsSL "$BASE_URL/SHA256SUMS.txt" -o "$TMP_DIR/SHA256SUMS.txt" 2>/dev/null; then
  EXPECTED="$(awk -v f="$ASSET" '$2 == f {print $1}' "$TMP_DIR/SHA256SUMS.txt")"
  if [ -n "$EXPECTED" ]; then
    ACTUAL="$(shasum -a 256 "$TMP_DIR/workbench" | awk '{print $1}')"
    if [ "$EXPECTED" != "$ACTUAL" ]; then
      echo "Checksum verification failed!" >&2
      echo "  expected: $EXPECTED" >&2
      echo "  actual:   $ACTUAL" >&2
      exit 1
    fi
    echo "SHA256 checksum verified."
  fi
fi

mkdir -p "$INSTALL_DIR"
mv "$TMP_DIR/workbench" "$INSTALL_DIR/workbench"
chmod +x "$INSTALL_DIR/workbench"

echo ""
echo "Installed Workbench to: $INSTALL_DIR/workbench"
echo "Next step (initialize config + macOS Desktop Helper):"
echo "  $INSTALL_DIR/workbench setup --desktop --any-app --create-signing-cert --prompt-permissions"
echo ""
echo "Then verify with:"
echo "  $INSTALL_DIR/workbench doctor"
