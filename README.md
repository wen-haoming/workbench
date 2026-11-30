# Workbench

**English** | [简体中文](./README.zh-CN.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20Universal2%20%7C%20Windows-lightgrey.svg)](#quick-start)
[![MCP](https://img.shields.io/badge/Protocol-MCP%20stdio-00ADD8.svg)](#mcp-client-setup)

**Workbench** is a zero-dependency, single-binary local [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) server and Computer-Use runtime built in Go + native macOS cgo (`Accessibility`, `CoreGraphics`, `ScreenCaptureKit`). It works out of the box with **Claude Desktop**, **Cursor**, **Windsurf**, **Gemini**, and any standard MCP stdio client.

## Architecture

```mermaid
flowchart TB
    subgraph Clients["MCP Clients (stdio)"]
        C1["Claude Desktop"]
        C2["Cursor"]
        C3["Windsurf / VS Code"]
        C4["Gemini"]
    end

    subgraph Core["Workbench Core (Single Go Universal2 Binary)"]
        MCP["MCP stdio Server & Dispatcher"]
        AUDIT["Audit Logger (Redacted JSONL)"]
        MCP --> AUDIT
    end

    subgraph Backends["Execution Backends"]
        DESK["macOS Desktop Worker<br/>(Workbench Desktop.app: cgo AX / CG / ScreenCaptureKit<br/>+ Persistent Local Code-Signing Cert)"]
        BRW["Dual-Channel Browser<br/>(Chrome CDP WebSocket :9222 / ego lite Fallback)"]
        LOC["Local Runtime<br/>(Pure-Go HTTP Client, Allowlist Files, Tasks)"]
    end

    C1 & C2 & C3 & C4 <--> MCP
    MCP <--> DESK
    MCP <--> BRW
    MCP <--> LOC
```

## Features

- **Universal MCP stdio Server**: Works with any MCP-compatible client (`Claude Desktop`, `Cursor`, `Windsurf`, `Gemini`), exposing a single unified `workbench` tool with strict schema validation.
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

## Quick Start

### 1. Build & Initialize (macOS)

```bash
git clone https://github.com/wen-haoming/workbench.git
cd workbench

# Build Universal2 macOS + Windows binaries
./scripts/build.sh

# First-time setup: creates a persistent local signing cert, installs binary & config,
# signs & starts Workbench Desktop.app, and prompts for macOS Accessibility permission
./dist/workbench setup --desktop --any-app --create-signing-cert --prompt-permissions
```

Run diagnostics anytime to verify permissions, worker heartbeat, and configuration:

```bash
~/.local/share/workbench/workbench doctor
```

### 2. Enable Fast Chrome CDP Mode (Optional, Recommended)

Launch Chrome with remote debugging enabled so Workbench can automate your existing logged-in tabs directly via CDP:

```bash
open -na "Google Chrome" --args --remote-debugging-port=9222
```

## MCP Client Setup

### Claude Desktop / Cursor / Windsurf

Add the following to your MCP configuration (`claude_desktop_config.json`, `~/.cursor/mcp.json`, or `~/.codeium/windsurf/mcp_config.json`):

```json
{
  "mcpServers": {
    "workbench": {
      "command": "/Users/YOUR_USERNAME/.local/share/workbench/workbench",
      "args": [
        "--config",
        "/Users/YOUR_USERNAME/.local/share/workbench/gemini-config.json"
      ]
    }
  }
}
```

### Gemini App

Register in **Gemini App -> Custom -> Local MCP**:
- **Command**: `~/.local/share/workbench/workbench`
- **Args**: `--config ~/.local/share/workbench/gemini-config.json`

## Available MCP Operations

The exposed `workbench` tool routes requests via the `operation` parameter:

| Category | Operations | Description |
| :--- | :--- | :--- |
| **Desktop (macOS)** | `desktop_apps`, `desktop_windows`, `desktop_open`, `desktop_inspect`, `desktop_action`, `desktop_stop` | List/open apps, inspect Accessibility tree (`elem_N`), click/paste/type/press/scroll, capture Set-of-Mark screenshots |
| **Browser** | `browser_read`, `browser_use`, `browser_observe` | Read a page once or drive multi-step interactive sessions via Chrome CDP (`:9222`) or `ego lite` |
| **HTTP** | `http_request` | Fast pure-Go HTTP requests (`GET`/`POST`/etc.) with redacted audit logging |
| **Files** | `list_allowed_files`, `read_allowed_file`, `write_allowed_file` | Directory listing, bounded file reads, and safe writes |
| **Tasks & Checks** | `list_tasks`, `run_task`, `check_project` | Execute registered project scripts and pre-commit checks |

## CLI Subcommands

```bash
workbench setup [--desktop] [--any-app] [--full-access] [--create-signing-cert] [--prompt-permissions]
workbench uninstall [--purge]
workbench doctor
workbench config
workbench http <url> [method]
workbench desktop apps|windows|open <app>|inspect <app>|stop
workbench files list|read|write
workbench tasks list|run <taskName>
workbench browser read <url>
workbench exec '<json>'
```

## License

[MIT](./LICENSE)# Workbench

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
