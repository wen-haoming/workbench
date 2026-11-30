# Workbench

**English** | [简体中文](./README.zh-CN.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20Universal2%20%7C%20Windows-lightgrey.svg)](#quick-start-macos)

**Workbench** is a zero-dependency, single-binary local MCP server and Computer-Use runtime built in Go + native macOS cgo (`Accessibility`, `CoreGraphics`, `ScreenCaptureKit`), designed for fast, token-efficient execution in Gemini and other MCP clients.

## Features

- **Single Universal2 Binary**: Pure Go standard library + macOS cgo (`x86_64 + arm64` fat binary on macOS, plus cross-compiled `windows/amd64` and `windows/arm64`). No Node.js, Python, or external runtime required.
- **Native macOS Desktop Control**:
  - Auto-resolves app display names (e.g. `WorkBuddy`, `WeChat`, `Calculator`) to Bundle IDs.
  - Pruned, compact Accessibility tree snapshots (`elem_N`) with `query` filtering.
  - Reliable Unicode/Chinese input via system pasteboard (`paste_text`) and targeted `CGEventPostToPid` key events.
  - Automatic silent cursor restoration (`CGWarpMouseCursorPosition`) after click/scroll batches so the pointer never stays stranded.
  - Macro actions (`click_by_name`, `wait_until_stable`) and optional pure-Go **Set-of-Mark** numbered bounding-box screenshots (`annotateScreenshot=true`).
  - Persistent local code-signing certificate (`--create-signing-cert`) so future rebuilds preserve macOS TCC Accessibility & Screen Recording permissions.
- **Dual-Channel Browser Automation**:
  - **Fast CDP Direct Channel**: Zero-dependency RFC 6455 WebSocket + native Chrome DevTools Protocol (`Page`, `Accessibility.getFullAXTree`, `DOM`, `Input`) when a local browser debugging port (`9222`) is active.
  - **Automatic Fallback**: Falls back to `ego lite` automatically when no CDP port is listening.
- **Lightweight HTTP Client (`http_request`)**: Pure Go `net/http` client for millisecond API/doc requests without launching a browser, with automatic header redaction in audit logs.
- **Files, Tasks & Shell**: Allowlist or `fullAccess` file operations, bounded-buffer task/command execution, and built-in `workbench doctor` diagnostics.

## Quick Start (macOS)

```bash
git clone https://github.com/wen-haoming/workbench.git
cd workbench

# Build Universal2 macOS + Windows binaries
./scripts/build.sh

# First-time setup: creates a persistent local signing cert, installs binary & config,
# signs & starts Workbench Desktop.app, and prompts for macOS Accessibility permission
./dist/workbench setup --desktop --any-app --create-signing-cert --prompt-permissions
```

Register in **Gemini App -> Custom -> Local MCP**:
- **Command**: `~/.local/share/workbench/workbench`
- **Args**: `--config ~/.local/share/workbench/gemini-config.json`

### Optional: Enable Fast Chrome CDP Mode

Launch Chrome with remote debugging enabled to reuse your existing logged-in tabs:

```bash
open -na "Google Chrome" --args --remote-debugging-port=9222
```

## CLI Subcommands

```bash
workbench setup [--desktop] [--any-app] [--full-access] [--create-signing-cert] [--prompt-permissions]
workbench uninstall [--purge]
workbench doctor
workbench http <url> [method]
workbench desktop apps|windows|open <app>|inspect <app>|stop
workbench files list|read|write
workbench tasks list|run <taskName>
workbench browser read <url>
```

## License

[MIT](./LICENSE)
