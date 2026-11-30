# Workbench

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
