---
name: workbench
description: 执行本机开发与桌面任务的统一工作流（macOS / Windows）。当用户要求运行项目检查、执行已登记脚本、读写本机目录文件、发起 HTTP 请求、查证网页，或操控 macOS 原生桌面应用时自动启用，无需用户点名工具或技能名称。
---
# Workbench

优先调用本地 MCP 工具 `workbench` 完成本机操作。每次调用通过 `operation` 选择一项操作，并严格只传该操作允许的参数。多步骤任务先给简短计划，再按计划执行，最后汇报真实结果与待查事项。

## 适用意图（自动触发）

- 规划并执行提交前检查（`check_project`），运行已登记的检查脚本并核对官方文档
- 查看并运行本机已登记的命令或脚本（`list_tasks` / `run_task`）
- 列出、读取或写入本机允许目录内的文本文件（`list_allowed_files` / `read_allowed_file` / `write_allowed_file`）
- 发起轻量级 HTTP 请求（`http_request`）或浏览器网页查证（`browser_read` / `browser_use` / `browser_observe`）
- 操作本机已授权的 macOS 原生桌面应用与计算器（`desktop_*` / `calculator_add`）

## 操作规范

- **提交前检查**：调用 `operation=check_project`（不传额外参数），一次返回已登记脚本结果与配置文档内容。
- **单页网页查证**：仅需阅读一个页面时，优先调用 `operation=http_request` 或 `operation=browser_read`（只传 `url`）。
- **脚本与任务**：先用 `operation=list_tasks` 查看已登记任务，再用 `operation=run_task` 传入 `taskName` 执行，并依据真实退出状态和输出汇报。
- **文件读写与检索**：找文件优先用 `find_files`，搜代码用 `grep_files`，读大文件用 `read_allowed_file(startLine,endLine)` 分段读取；局部改代码优先用 `patch_file`（单处或 `edits` 批量替换），仅新建或整文件重写时使用 `write_allowed_file`。写入前确认路径与是否允许覆盖，写入后按需回读核验。
- **桌面应用（仅 macOS）**：
  - 用 `desktop_apps` 查看授权列表，`desktop_open` 打开，`desktop_inspect` 读取无障碍树与 `Snapshot ID`（Canvas/Electron 应用可开启 `includeOCR=true` 或 `annotateScreenshot=true`）。
  - 将同一应用与一次性 `snapshot` 交给 `desktop_action`（`click` / `click_by_name` / `paste_text` / `set_value` / `type` / `press` / `scroll` / `wait_until_stable`），操作后核对返回的 `observed_visual_change` 或重新 `desktop_inspect`。
  - 涉及删除、发送、支付、授权等高危操作时，如触发安全拦截，需向用户确认后再传 `confirmRisky=true`。
  - 执行过程中用户按 `Esc` 或物理移动鼠标超过 `180pt` 会立即触发急停，遇急停应立刻停止重试并向用户确认。

## 兜底与边界

- 若当前会话尚未接入本地 MCP `workbench`，可在终端运行 `~/.local/share/workbench/workbench doctor` 检查运行状态与权限配置（Windows 为 `%LOCALAPPDATA%\workbench\workbench.exe`）。
- 遇到权限不足、心跳未就绪、超时、参数被拒或平台不支持提示时，如实报告真实输出与缺口，不推测未执行的结果。
