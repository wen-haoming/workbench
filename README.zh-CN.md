# Workbench

[English](./README.md) | **简体中文**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20Universal2%20%7C%20Windows-lightgrey.svg)](#快速开始)
[![MCP](https://img.shields.io/badge/Protocol-MCP%20stdio-00ADD8.svg)](#mcp-客户端接入)

**Workbench** 是一个零外部运行时依赖、单文件分发的本地 [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) 服务端与 Computer-Use 运行时，基于 Go 与原生 macOS cgo（`Accessibility`、`CoreGraphics`、`ScreenCaptureKit`）构建，开箱兼容 **Claude Desktop**、**Cursor**、**Windsurf**、**Gemini** 及任意标准 MCP stdio 客户端。

## 系统架构

```mermaid
flowchart TB
    subgraph Clients["MCP 客户端 (stdio)"]
        C1["Claude Desktop"]
        C2["Cursor"]
        C3["Windsurf / VS Code"]
        C4["Gemini"]
    end

    subgraph Core["Workbench 核心 (单文件 Go Universal2 二进制)"]
        MCP["MCP stdio 服务端 & 调度器"]
        AUDIT["审计日志 (脱敏 JSONL)"]
        MCP --> AUDIT
    end

    subgraph Backends["执行后端"]
        DESK["macOS 桌面助手<br/>(Workbench Desktop.app: cgo AX / CG / ScreenCaptureKit<br/>+ 本地持久化代码签名证书)"]
        BRW["双通道浏览器引擎<br/>(Chrome CDP WebSocket :9222 / ego lite 兜底)"]
        LOC["本地运行时<br/>(纯 Go HTTP 客户端、白名单文件、任务执行)"]
    end

    C1 & C2 & C3 & C4 <--> MCP
    MCP <--> DESK
    MCP <--> BRW
    MCP <--> LOC
```

## 核心特性

- **通用 MCP stdio 服务端**：兼容主流 MCP 客户端（`Claude Desktop`、`Cursor`、`Windsurf`、`Gemini`），通过统一的 `workbench` 工具与严格 Schema 校验暴露能力。
- **单文件 Universal2 二进制**：纯 Go 标准库 + macOS cgo（macOS 下构建 `x86_64 + arm64` 通用二进制，并交叉编译 `windows/amd64` 与 `windows/arm64`），无需 Node.js、Python 或额外运行时。
- **原生 macOS 桌面控制**：
  - 自动将应用显示名称（如 `WorkBuddy`、`WeChat`、`Calculator`）解析为 Bundle ID。
  - 精简压缩的无障碍树快照（`elem_N`），支持 `query` 关键字过滤。
  - 通过系统剪贴板（`paste_text`）与定向 `CGEventPostToPid` 按键事件稳定输入中文和 Unicode 文本。
  - 点击或滚动操作结束后通过 `CGWarpMouseCursorPosition` 静默恢复鼠标位置，不打断当前操作。
  - 支持宏操作（`click_by_name`、`wait_until_stable`）及纯 Go 绘制的 **Set-of-Mark** 编号框截图（`annotateScreenshot=true`）。
  - 支持持久化本地代码签名证书（`--create-signing-cert`），后续重新编译不会重置 macOS 的「辅助功能」和「屏幕录制」TCC 授权。
- **双通道浏览器自动化**：
  - **CDP 直连高速通道**：检测到本地浏览器调试端口（`9222`）时，通过零依赖 RFC 6455 WebSocket 直连 Chrome DevTools Protocol（`Page`、`Accessibility.getFullAXTree`、`DOM`、`Input`）。
  - **自动降级回退**：无可用 CDP 端口时自动回退至 `ego lite`。
- **轻量级 HTTP 客户端（`http_request`）**：基于纯 Go `net/http` 的毫秒级接口与文档请求能力，无需启动浏览器，审计日志自动对敏感请求头脱敏。
- **文件、任务与诊断**：支持白名单目录或 `fullAccess` 文件读写、有界缓冲区任务/命令执行，以及内置 `workbench doctor` 一键自检。

## 快速开始

### 1. 编译与初始化（macOS）

```bash
git clone https://github.com/wen-haoming/workbench.git
cd workbench

# 编译 macOS Universal2 及 Windows 可执行文件
./scripts/build.sh

# 首次初始化：创建并信任本地代码签名证书、安装二进制与配置、
# 签名并启动 Workbench Desktop.app，同时引导授予 macOS 辅助功能权限
./dist/workbench setup --desktop --any-app --create-signing-cert --prompt-permissions
```

随时运行自检命令验证系统权限、桌面助手心跳与配置状态：

```bash
~/.local/share/workbench/workbench doctor
```

### 2. 开启 Chrome CDP 高速模式（推荐）

使用远程调试端口启动 Chrome，可直接复用当前已登录的标签页：

```bash
open -na "Google Chrome" --args --remote-debugging-port=9222
```

## MCP 客户端接入

### Claude Desktop / Cursor / Windsurf

将以下配置添加到对应客户端的 MCP 配置文件（`claude_desktop_config.json`、`~/.cursor/mcp.json` 或 `~/.codeium/windsurf/mcp_config.json`）：

```json
{
  "mcpServers": {
    "workbench": {
      "command": "/Users/你的用户名/.local/share/workbench/workbench",
      "args": [
        "--config",
        "/Users/你的用户名/.local/share/workbench/gemini-config.json"
      ]
    }
  }
}
```

### Gemini App

在 **Gemini App -> Custom -> Local MCP** 中添加配置：
- **Command**：`~/.local/share/workbench/workbench`
- **Args**：`--config ~/.local/share/workbench/gemini-config.json`

## 可用 MCP 操作一览

`workbench` 工具通过 `operation` 参数路由到以下能力：

| 类别 | 操作 (`operation`) | 说明 |
| :--- | :--- | :--- |
| **桌面控制 (macOS)** | `desktop_apps`, `desktop_windows`, `desktop_open`, `desktop_inspect`, `desktop_action`, `desktop_stop` | 列出/打开应用、读取无障碍树 (`elem_N`)、点击/粘贴/输入/按键/滚动、Set-of-Mark 截图 |
| **浏览器自动化** | `browser_read`, `browser_use`, `browser_observe` | 单页读取或通过 Chrome CDP (`:9222`) / `ego lite` 进行多步交互 |
| **HTTP 请求** | `http_request` | 毫秒级纯 Go HTTP 请求（`GET`/`POST` 等），审计日志自动脱敏 |
| **文件操作** | `list_allowed_files`, `read_allowed_file`, `write_allowed_file` | 白名单目录浏览、有界文件读取与安全写入 |
| **任务与检查** | `list_tasks`, `run_task`, `check_project` | 运行已登记的项目脚本与提交前检查 |

## CLI 子命令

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

## 开源协议

[MIT](./LICENSE)# Workbench

[English](./README.md) | **简体中文**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20Universal2%20%7C%20Windows-lightgrey.svg)](#快速开始macos)

**Workbench** 是一个零外部运行时依赖、单文件分发的本地 MCP 服务端与 Computer-Use 运行时，基于 Go 与原生 macOS cgo（`Accessibility`、`CoreGraphics`、`ScreenCaptureKit`）构建，专为 Gemini 及其他 MCP 客户端提供低延迟、高 Token 效率的本地执行能力。

## 核心特性

- **单文件 Universal2 二进制**：纯 Go 标准库 + macOS cgo（macOS 下构建 `x86_64 + arm64` 通用二进制，并交叉编译 `windows/amd64` 与 `windows/arm64`），无需 Node.js、Python 或额外运行时。
- **原生 macOS 桌面控制**：
  - 自动将应用显示名称（如 `WorkBuddy`、`WeChat`、`Calculator`）解析为 Bundle ID。
  - 精简压缩的无障碍树快照（`elem_N`），支持 `query` 关键字过滤。
  - 通过系统剪贴板（`paste_text`）与定向 `CGEventPostToPid` 按键事件稳定输入中文和 Unicode 文本。
  - 点击或滚动操作结束后通过 `CGWarpMouseCursorPosition` 静默恢复鼠标位置，不打断当前操作。
  - 支持宏操作（`click_by_name`、`wait_until_stable`）及纯 Go 绘制的 **Set-of-Mark** 编号框截图（`annotateScreenshot=true`）。
  - 支持持久化本地代码签名证书（`--create-signing-cert`），后续重新编译不会重置 macOS 的「辅助功能」和「屏幕录制」TCC 授权。
- **双通道浏览器自动化**：
  - **CDP 直连高速通道**：检测到本地浏览器调试端口（`9222`）时，通过零依赖 RFC 6455 WebSocket 直连 Chrome DevTools Protocol（`Page`、`Accessibility.getFullAXTree`、`DOM`、`Input`）。
  - **自动降级回退**：无可用 CDP 端口时自动回退至 `ego lite`。
- **轻量级 HTTP 客户端（`http_request`）**：基于纯 Go `net/http` 的毫秒级接口与文档请求能力，无需启动浏览器，审计日志自动对敏感请求头脱敏。
- **文件、任务与诊断**：支持白名单目录或 `fullAccess` 文件读写、有界缓冲区任务/命令执行，以及内置 `workbench doctor` 一键自检。

## 快速开始（macOS）

```bash
git clone https://github.com/wen-haoming/workbench.git
cd workbench

# 编译 macOS Universal2 及 Windows 可执行文件
./scripts/build.sh

# 首次初始化：创建并信任本地代码签名证书、安装二进制与配置、
# 签名并启动 Workbench Desktop.app，同时引导授予 macOS 辅助功能权限
./dist/workbench setup --desktop --any-app --create-signing-cert --prompt-permissions
```

在 **Gemini App -> Custom -> Local MCP** 中添加配置：
- **Command**：`~/.local/share/workbench/workbench`
- **Args**：`--config ~/.local/share/workbench/gemini-config.json`

### 可选：开启 Chrome CDP 高速模式

使用远程调试端口启动 Chrome，可直接复用当前已登录的标签页：

```bash
open -na "Google Chrome" --args --remote-debugging-port=9222
```

## CLI 子命令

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

## 开源协议

[MIT](./LICENSE)
