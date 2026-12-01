package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"tether/internal/mcp"
)

type domainToolSpec struct {
	Def       mcp.ToolDefinition
	AllowedOp []string
	FixedOp   string
}

func (d *Dispatcher) domainSpecs() []domainToolSpec {
	return []domainToolSpec{
		{
			AllowedOp: []string{"list_allowed_files", "find_files", "grep_files", "read_allowed_file"},
			Def: mcp.ToolDefinition{
				Name:        "files_read",
				Title:       "Files (Read & Search)",
				Description: "只读浏览与检索本机文件：list_allowed_files 列目录，find_files 按 glob 找文件，grep_files 搜内容，read_allowed_file 按行分段或全文读文件。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(false),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation":       map[string]any{"type": "string", "enum": []string{"list_allowed_files", "find_files", "grep_files", "read_allowed_file"}},
						"directoryPath":   map[string]any{"type": "string", "description": "list_allowed_files/find_files/grep_files 的绝对目录或文件路径"},
						"filePath":        map[string]any{"type": "string", "description": "read_allowed_file 的绝对文件路径"},
						"startLine":       map[string]any{"type": "number", "description": "起始行号（1-indexed）"},
						"endLine":         map[string]any{"type": "number", "description": "结束行号（1-indexed，含）"},
						"withLineNumbers": map[string]any{"type": "boolean", "description": "是否附带行号输出"},
						"query":           map[string]any{"type": "string", "description": "grep_files 搜索关键词或正则"},
						"isRegex":         map[string]any{"type": "boolean", "description": "grep_files 是否使用正则表达式"},
						"caseInsensitive": map[string]any{"type": "boolean", "description": "grep_files 是否忽略大小写"},
						"filePattern":     map[string]any{"type": "string", "description": "grep_files 文件名 glob 过滤（如 *.go）"},
						"pattern":         map[string]any{"type": "string", "description": "find_files 文件名 glob 匹配模式"},
						"maxResults":      map[string]any{"type": "number", "description": "最大返回条数"},
						"maxDepth":        map[string]any{"type": "number", "description": "find_files 最大递归深度，默认 10"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"patch_file", "write_allowed_file"},
			Def: mcp.ToolDefinition{
				Name:        "files_write",
				Title:       "Files (Edit & Write)",
				Description: "修改或写入本机文件：局部改代码优先用 patch_file(oldText+newText 或 edits)，新建或整文件重写用 write_allowed_file。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(false),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation", "filePath"},
					"properties": map[string]any{
						"operation":  map[string]any{"type": "string", "enum": []string{"patch_file", "write_allowed_file"}},
						"filePath":   map[string]any{"type": "string", "description": "目标绝对文件路径"},
						"oldText":    map[string]any{"type": "string", "description": "patch_file 待替换的原始文本块"},
						"newText":    map[string]any{"type": "string", "description": "patch_file 替换后的新文本块"},
						"replaceAll": map[string]any{"type": "boolean", "description": "patch_file 是否替换全部匹配项"},
						"edits": map[string]any{
							"type":        "array",
							"description": "patch_file 批量替换项列表",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"oldText", "newText"},
								"properties": map[string]any{
									"oldText":    map[string]any{"type": "string"},
									"newText":    map[string]any{"type": "string"},
									"replaceAll": map[string]any{"type": "boolean"},
								},
							},
						},
						"text":      map[string]any{"type": "string", "description": "write_allowed_file 文件正文"},
						"overwrite": map[string]any{"type": "boolean", "description": "write_allowed_file 是否允许覆盖已有文件，默认 false"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"list_tasks", "run_task", "run_command", "check_project"},
			Def: mcp.ToolDefinition{
				Name:        "tasks",
				Title:       "Tasks & Commands",
				Description: "运行本机脚本与项目检查：list_tasks 列任务，run_task 执行已登记任务，check_project 运行预设检查，run_command 执行 shell 命令（需开启 fullAccess）。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(false),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation": map[string]any{"type": "string", "enum": []string{"list_tasks", "run_task", "run_command", "check_project"}},
						"taskName":  map[string]any{"type": "string", "description": "list_tasks 返回的已登记任务名"},
						"command":   map[string]any{"type": "string", "description": "run_command 要执行的 shell 命令"},
						"cwd":       map[string]any{"type": "string", "description": "run_command 工作目录"},
						"timeoutMs": map[string]any{"type": "number", "description": "run_command 超时时间（毫秒）"},
					},
				},
			},
		},
		{
			FixedOp:   "http_request",
			AllowedOp: []string{"http_request"},
			Def: mcp.ToolDefinition{
				Name:        "http",
				Title:       "HTTP Request",
				Description: "轻量级纯 Go HTTP/HTTPS 请求（毫秒级，无需启动浏览器），适合接口调试和静态网页拉取。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(true),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"url"},
					"properties": map[string]any{
						"url":       map[string]any{"type": "string", "description": "目标 HTTP(S) URL"},
						"method":    map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}, "description": "请求方法，默认 GET"},
						"headers":   map[string]any{"type": "object", "description": "请求头键值对"},
						"body":      map[string]any{"type": "string", "description": "请求体文本"},
						"timeoutMs": map[string]any{"type": "number", "description": "超时时间（毫秒）"},
						"maxBytes":  map[string]any{"type": "number", "description": "最大读取字节数（默认 65536，上限 524288）"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"browser_read", "browser_use", "browser_observe"},
			Def: mcp.ToolDefinition{
				Name:        "browser",
				Title:       "Browser Automation",
				Description: "驱动本地浏览器（Chrome CDP / ego lite）：browser_read 单次读取渲染后网页，browser_use(open/click/fill/press/stop/close) 交互操作，browser_observe(snapshot/tabs) 读取快照和标签页。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(true),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation": map[string]any{"type": "string", "enum": []string{"browser_read", "browser_use", "browser_observe"}},
						"action":    map[string]any{"type": "string", "enum": []string{"open", "click", "fill", "press", "stop", "close", "snapshot", "tabs"}, "description": "browser_use 或 browser_observe 动作"},
						"url":       map[string]any{"type": "string", "description": "目标 HTTP(S) URL"},
						"selector":  map[string]any{"type": "string", "description": "网页快照中的 @编号"},
						"text":      map[string]any{"type": "string", "description": "fill 填写文本"},
						"key":       map[string]any{"type": "string", "description": "press 按键"},
						"session":   map[string]any{"type": "string", "description": "上一次返回的 session ID"},
						"tab":       map[string]any{"type": "string", "description": "标签页 ID，默认 p1"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"desktop_apps", "desktop_windows", "desktop_inspect"},
			Def: mcp.ToolDefinition{
				Name:        "desktop_read",
				Title:       "Desktop (Inspect & Observe)",
				Description: "只读观察 macOS 桌面应用：desktop_apps 列授权应用，desktop_windows 列窗口，desktop_inspect 读取无障碍树、Vision OCR 与压缩 JPEG 截图并返回 Snapshot ID。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(false),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation":          map[string]any{"type": "string", "enum": []string{"desktop_apps", "desktop_windows", "desktop_inspect"}},
						"app":                map[string]any{"type": "string", "description": "应用名（如 微信、TextEdit）或 Bundle ID"},
						"pid":                map[string]any{"type": "number", "description": "目标进程 PID"},
						"windowId":           map[string]any{"type": "number", "description": "目标窗口 CGWindowID"},
						"query":              map[string]any{"type": "string", "description": "按名称/值/角色模糊筛选返回控件"},
						"includeScreenshot":  map[string]any{"type": "boolean", "description": "是否附带目标窗口压缩截图（JPEG）"},
						"annotateScreenshot": map[string]any{"type": "boolean", "description": "是否在截图上叠加 Set-of-Mark 红色编号框"},
						"imageMaxEdge":       map[string]any{"type": "number", "description": "返回截图长边最大像素（默认 1536，范围 256–4096）"},
						"includeOCR":         map[string]any{"type": "boolean", "description": "是否强制运行 Vision OCR 识别窗口文字"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"desktop_open", "desktop_action", "desktop_stop", "calculator_add"},
			Def: mcp.ToolDefinition{
				Name:        "desktop_act",
				Title:       "Desktop (Control & Actions)",
				Description: "操控 macOS 桌面应用（操作后自动归位光标）：desktop_open 打开应用，desktop_action 执行单步或批量动作（click/double_click/right_click/hover/drag/click_by_name/paste_text/set_value/type/press/menu/scroll/wait/wait_until_stable，coordSpace 支持 window/screenshot/normalized 0–1000），desktop_stop 急停，calculator_add 原生计算器。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(false),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation": map[string]any{"type": "string", "enum": []string{"desktop_open", "desktop_action", "desktop_stop", "calculator_add"}},
						"app":       map[string]any{"type": "string", "description": "应用名或 Bundle ID"},
						"inspect":   map[string]any{"type": "boolean", "description": "desktop_open 打开后是否直接返回窗口快照与控件树，默认 true"},
						"snapshot":  map[string]any{"type": "string", "description": "最近一次返回的 Snapshot ID"},
						"action":    map[string]any{"type": "string", "enum": []string{"click", "double_click", "right_click", "hover", "drag", "click_by_name", "paste_text", "set_value", "type", "press", "menu", "scroll", "wait", "wait_until_stable"}},
						"actions": map[string]any{
							"type":        "array",
							"description": "连续动作列表",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"action"},
								"properties": map[string]any{
									"action":          map[string]any{"type": "string", "enum": []string{"click", "double_click", "right_click", "hover", "drag", "click_by_name", "paste_text", "set_value", "type", "press", "menu", "scroll", "wait", "wait_until_stable"}},
									"element":         map[string]any{"type": "string"},
									"name":            map[string]any{"type": "string"},
									"text":            map[string]any{"type": "string"},
									"replace":         map[string]any{"type": "boolean"},
									"submit":          map[string]any{"type": "boolean"},
									"key":             map[string]any{"type": "string"},
									"direction":       map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
									"menuPath":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
									"x":               map[string]any{"type": "number"},
									"y":               map[string]any{"type": "number"},
									"toX":             map[string]any{"type": "number"},
									"toY":             map[string]any{"type": "number"},
									"coordSpace":      map[string]any{"type": "string", "enum": []string{"window", "screenshot", "normalized"}},
									"forceCoordinate": map[string]any{"type": "boolean"},
									"waitMs":          map[string]any{"type": "number"},
									"timeoutMs":       map[string]any{"type": "number"},
								},
							},
						},
						"element":            map[string]any{"type": "string", "description": "快照中的 elem_N 或 ocr_N 控件编号"},
						"name":               map[string]any{"type": "string", "description": "click_by_name 目标控件名称"},
						"text":               map[string]any{"type": "string", "description": "输入文本（中文/Electron 优先用 paste_text）"},
						"key":                map[string]any{"type": "string", "description": "按键或组合键（如 return/cmd+a/escape）"},
						"direction":          map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}, "description": "滚动方向"},
						"menuPath":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "菜单路径，如 [\"File\", \"Save\"]"},
						"x":                  map[string]any{"type": "number", "description": "横向坐标（window 点 / screenshot 像素 / normalized 0–1000 横向）"},
						"y":                  map[string]any{"type": "number", "description": "纵向坐标（window 点 / screenshot 像素 / normalized 0–1000 纵向）"},
						"toX":                map[string]any{"type": "number", "description": "drag 终点横向坐标"},
						"toY":                map[string]any{"type": "number", "description": "drag 终点纵向坐标"},
						"coordSpace":         map[string]any{"type": "string", "enum": []string{"window", "screenshot", "normalized"}, "description": "坐标空间：window（点）、screenshot（像素）或 normalized（0–1000 归一化，x 横向 y 纵向）"},
						"forceCoordinate":    map[string]any{"type": "boolean", "description": "跳过 AXPress 强制使用坐标点击"},
						"replace":            map[string]any{"type": "boolean", "description": "输入前先 Cmd+A 清空原内容"},
						"submit":             map[string]any{"type": "boolean", "description": "输入后自动按回车发送"},
						"waitMs":             map[string]any{"type": "number", "description": "wait 等待毫秒数（50–5000）"},
						"timeoutMs":          map[string]any{"type": "number", "description": "wait_until_stable 超时毫秒数"},
						"includeScreenshot":  map[string]any{"type": "boolean", "description": "动作完成后是否附带压缩截图（JPEG）"},
						"annotateScreenshot": map[string]any{"type": "boolean", "description": "是否在截图上叠加 Set-of-Mark 红色编号框"},
						"imageMaxEdge":       map[string]any{"type": "number", "description": "返回截图长边最大像素（默认 1536）"},
						"confirmRisky":       map[string]any{"type": "boolean", "description": "明确确认支付/转账/永久删除等高危操作"},
						"diffOnly":           map[string]any{"type": "boolean", "description": "desktop_action 仅返回操作前后的控件树增量 Diff（added/removed/changed），省略完整 elements 列表以节省 Token，默认 false"},
						"left":               map[string]any{"type": "number", "description": "calculator_add 左操作数（0–999 整数）"},
						"right":              map[string]any{"type": "number", "description": "calculator_add 右操作数（0–999 整数）"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"skill_list", "skill_read", "skill_install", "skill_toggle", "skill_delete"},
			Def: mcp.ToolDefinition{
				Name:        "skills",
				Title:       "Plugin Skill Hub",
				Description: "管理 Workbench 内置插件 Skill（零污染、跨账号共用）：skill_list、skill_read、skill_install、skill_toggle、skill_delete。" + EnabledSkillIndexSummary(d.cfg),
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(true),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation":       map[string]any{"type": "string", "enum": []string{"skill_list", "skill_read", "skill_install", "skill_toggle", "skill_delete"}},
						"name":            map[string]any{"type": "string", "description": "Skill 名称"},
						"url":             map[string]any{"type": "string", "description": "skill_install 在线导入的 GitHub/Gist 链接"},
						"text":            map[string]any{"type": "string", "description": "skill_install 本地导入的 SKILL.md 内容"},
						"overwrite":       map[string]any{"type": "boolean", "description": "skill_install 是否覆盖已有 Skill"},
						"includeDisabled": map[string]any{"type": "boolean", "description": "skill_list 是否包含已禁用项"},
						"enabled":         map[string]any{"type": "boolean", "description": "skill_toggle 启用或禁用状态"},
					},
				},
			},
		},
		{
			AllowedOp: []string{"js", "js_reset"},
			Def: mcp.ToolDefinition{
				Name:        "repl",
				Title:       "Persistent JS REPL",
				Description: "持久化嵌入式 JavaScriptCore REPL（Code-as-Action，减少多轮工具往返与 Token）：js(code,timeoutMs?) 在持久化沙箱中执行 JS（预加载 wb.desktop/wb.browser/wb.files/wb.http/wb.tasks/wb.write/wb.sleep/wb.findElement/wb.desktop.diff，变量跨轮保留），js_reset 重置会话。",
				Annotations: &mcp.ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					OpenWorldHint:   boolPtr(true),
				},
				InputSchema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"operation"},
					"properties": map[string]any{
						"operation": map[string]any{"type": "string", "enum": []string{"js", "js_reset"}},
						"code":      map[string]any{"type": "string", "description": "js 要执行的 JavaScript 代码片段（持久化会话，预加载 wb.*）"},
						"timeoutMs": map[string]any{"type": "number", "description": "单次 Cell 执行超时毫秒数（默认 30000，上限 120000）"},
					},
				},
			},
		},
	}
}

// DomainToolDefinitions returns all focused domain MCP tool definitions.
func (d *Dispatcher) DomainToolDefinitions() []mcp.ToolDefinition {
	specs := d.domainSpecs()
	out := make([]mcp.ToolDefinition, 0, len(specs))
	for _, s := range specs {
		out = append(out, s.Def)
	}
	return out
}

// RegisterDomainTools registers all focused domain tools on srv with strict per-domain operation scoping.
func (d *Dispatcher) RegisterDomainTools(srv *mcp.Server) {
	for _, spec := range d.domainSpecs() {
		sp := spec
		srv.RegisterTool(sp.Def, func(ctx context.Context, args map[string]any) mcp.CallToolResult {
			callArgs := make(map[string]any, len(args)+1)
			for k, v := range args {
				callArgs[k] = v
			}
			if sp.FixedOp != "" {
				if rawOp, exists := callArgs["operation"]; exists && rawOp != nil {
					if opStr, ok := rawOp.(string); !ok || opStr != sp.FixedOp {
						return mcp.ErrorResult(fmt.Sprintf("工具 %s 仅支持 %s 操作", sp.Def.Name, sp.FixedOp))
					}
				}
				callArgs["operation"] = sp.FixedOp
			} else {
				op, _ := callArgs["operation"].(string)
				op = strings.TrimSpace(op)
				if op == "" {
					return mcp.ErrorResult(fmt.Sprintf("工具 %s 缺少必需参数 operation（可选：%s）", sp.Def.Name, strings.Join(sp.AllowedOp, "/")))
				}
				if !slices.Contains(sp.AllowedOp, op) {
					return mcp.ErrorResult(fmt.Sprintf("工具 %s 不支持操作 %s（仅支持：%s）", sp.Def.Name, op, strings.Join(sp.AllowedOp, "/")))
				}
			}
			return d.Execute(ctx, callArgs)
		})
	}
}
