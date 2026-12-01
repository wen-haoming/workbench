# Contributing to Workbench

Thank you for your interest in contributing to Workbench!

## Development Prerequisites

- **Go 1.24+**
- **macOS (for native desktop control builds)**: Xcode Command Line Tools (`xcode-select --install`) for cgo (`Accessibility`, `CoreGraphics`, `ScreenCaptureKit`, `Vision`).
- **Windows**: Standard Go toolchain (`CGO_ENABLED=0` builds file, HTTP, browser, and task capabilities; native desktop control is currently macOS-only).

## Local Build & Test

```bash
# Run the full unit test suite with race detection
go test -v -race ./...

# Build macOS Universal2 + Windows binaries and SHA256SUMS.txt
./scripts/build.sh

# Run local health diagnostics
./dist/workbench doctor
```

## Project Layout

- `cmd/workbench/`: CLI & MCP stdio entrypoint
- `internal/mcp/`: Zero-dependency MCP JSON-RPC stdio server
- `internal/config/`: Configuration loading, migration, and permission resolution
- `internal/desktop/`: Native macOS cgo bridge (AX / CoreGraphics / ScreenCaptureKit / Vision OCR)
- `internal/browser/`: Dual-channel browser automation (Chrome CDP WebSocket + fallback)
- `internal/tools/`: Unified tool dispatcher, safety guards, visual diff, files, HTTP, tasks, and `doctor`
- `internal/setup/`: Installer, local signing certificate helper, and LaunchAgent lifecycle
- `skills/workbench/`: Optional Agent Skill instructions for MCP clients

## Pull Request Guidelines

1. Keep external runtime dependencies at zero (Go standard library + OS frameworks only).
2. Add or update unit tests in `internal/.../*_test.go` and verify `go test -v -race ./...` passes.
3. Keep `README.md` and `README.zh-CN.md` in sync when changing CLI flags, config keys, or MCP operations.
4. Never commit personal paths, local API tokens, or machine-specific configs.
