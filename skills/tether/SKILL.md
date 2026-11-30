---
name: tether
description: 执行本机开发与桌面任务的统一工作流（macOS / Windows）。当用户要求规划并执行提交前检查、运行本机已登记的检查或脚本、打开官方文档核对版本/支持状态并给出出处、读写本机白名单文件、查证网页、启动已登记的编辑器扩展开发宿主、或操作本机已授权桌面应用与计算器时自动启用，无需用户点名工具或技能名称。
---
# Tether

在 Gemini 任务中优先调用正式本地 MCP 工具 `tether` 完成本机操作；不要回退到旧版 Node `workbench` 连接器。每次调用通过 `operation` 选择一项操作，并严格只传该操作允许的参数。多步骤任务先给简短计划，再按计划执行，最后汇报真实结果与待查事项。

## 适用意图（自动触发）

- 规划并执行提交前检查、项目检查，运行已登记的检查脚本并打开官方文档核对版本/支持状态与出处
- 查看并运行本机已登记的命令或例行脚本（如磁盘空间、Git 状态、测试脚本）
- 继续扩展调试、启动扩展开发宿主或让已构建的扩展在编辑器里跑起来
- 列出、读取或写入本机白名单目录内的文本文件
- 单页网页查证或多步骤浏览器交互（打开、观察、点击、填写、按键并关闭会话）
- 操作本机已授权的桌面应用（如 TextEdit、Preview）或原生计算器（macOS）

## 操作规范

- **提交前检查**：用户要求做默认项目检查或“规划提交前检查 -> 运行登记检查 -> 打开官方文档核对并给出处”时，先给出简短计划，再调用 `tether`（`operation=check_project`，不传额外参数）。它一次返回已登记脚本结果与配置文档内容；遇到明确缺口再追加 `run_task` 或 `browser_read`。
- **单页网页查证**：仅需阅读一个页面时，调用 `operation=browser_read` 并只传 `url`，一次完成打开、读取并关闭会话。
- **启动扩展调试**：用户要求启动、运行或继续调试编辑器扩展时，已知该项目的准确任务名时直接调用 `run_task`，仅在未知或有歧义时用 `list_tasks` 查找。把构建完成、启动命令成功、宿主窗口出现、扩展激活分别核对。启动命令成功后，有窗口或扩展日志证据再声称已打开或已激活。
- **脚本与任务**：先用 `operation=list_tasks` 查看已登记任务，再用 `operation=run_task` 只传 `taskName` 执行，并依据真实退出状态和输出汇报。
- **白名单文件**：使用 `list_allowed_files`（`directoryPath`）、`read_allowed_file`（`filePath`）、`write_allowed_file`（`filePath`、`text`、可选 `overwrite`）。写入前确认路径与是否允许覆盖，写入后回读核验。
- **浏览器交互**：用 `operation=browser_use`、`action=open` 和 `url` 创建会话；后续传回同一个 `session`，用 `operation=browser_observe`（`action=snapshot` 或 `tabs`）观察并按 `@编号` 定位操作，完成后 `action=close` 关闭会话。
- **桌面应用与计算器（macOS）**：用 `desktop_apps` 查看授权列表，`desktop_open`（`app`）打开，`desktop_inspect`（`app`、可选 `pid`）读取控件与 `Snapshot ID`，再将同一应用与一次性 `snapshot` 交给 `desktop_action`（`click`/`set_value`/`type`/`press`/`scroll`），操作后重新 `desktop_inspect` 核对状态。使用 `calculator_add`（`left`、`right`）时以原生计算器显示区回传值为准。

## 兜底与边界

- 若当前会话尚未接入本地 MCP `tether`，在已授权项目目录内可用本机 Go 二进制 CLI（`tether check`、`tether tasks list`、`tether exec '<json>'`）执行文件与脚本类任务；涉及浏览器或桌面应用时，如实提示需要在 Gemini 本地 MCP 中关联 `~/.local/share/tether/tether`（Windows 为 `%LOCALAPPDATA%\tether\tether.exe`）。
- 遇到权限不足、心跳未就绪、超时、参数被拒或平台不支持提示时，如实报告真实输出与缺口，不推测未执行的结果。
