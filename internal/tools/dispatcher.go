package tools

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/mcp"
)

// Dispatcher routes unified "workbench" operations for both MCP stdio and CLI modes.
type Dispatcher struct {
	cfg      *config.AppConfig
	audit    *audit.Logger
	browser  browserState
	desktop  desktopState
	repl     replState
	toolName string
}

// NewDispatcher creates a new Workbench operation dispatcher.
func NewDispatcher(cfg *config.AppConfig, logger *audit.Logger) *Dispatcher {
	return &Dispatcher{
		cfg:      cfg,
		audit:    logger,
		toolName: "workbench",
	}
}

// SetToolName overrides the exposed MCP tool name (default "workbench").
func (d *Dispatcher) SetToolName(name string) {
	if strings.TrimSpace(name) != "" {
		d.toolName = name
	}
}

func boolPtr(v bool) *bool { return &v }

// ToolDefinition returns the unified MCP tool schema for "workbench".
func (d *Dispatcher) ToolDefinition() mcp.ToolDefinition {
	name := d.toolName
	if name == "" {
		name = "workbench"
	}
	return mcp.ToolDefinition{
		Name:  name,
		Title: "Workbench",
		Description: "提交前检查用 check_project；轻量 API/网页请求优先用 http_request(url,method?,headers?,body?)（毫秒级无需启动浏览器）；需渲染 JS 或交互用 browser_read(url) / browser_use / browser_observe。" +
			"文件：list_allowed_files(directoryPath)，find_files(directoryPath,pattern?,maxResults?,maxDepth?)，grep_files(directoryPath,query,isRegex?,caseInsensitive?,filePattern?,maxResults?)，read_allowed_file(filePath,startLine?,endLine?,withLineNumbers?)，patch_file(filePath,oldText+newText|edits,replaceAll?)（局部编辑优先，省 Token），write_allowed_file(filePath,text,overwrite?)。" +
			"脚本：list_tasks，run_task(taskName)（开启 fullAccess 时可用 run_command）。" +
			"浏览器：browser_use(action=open/click/fill/press/stop/close,url/selector/text/key,session?)，browser_observe(action=snapshot/tabs,session)。" +
			"桌面（macOS 原生，app 支持应用名如 WorkBuddy/微信 或 Bundle ID，操作完自动归位光标）：" +
			"desktop_open(app,inspect?) 打开应用并默认直接返回首个窗口 snapshot 与精简控件树；" +
			"desktop_inspect(app,pid?,windowId?,query?,includeScreenshot?) 读取或按关键词筛选控件；" +
			"desktop_action(app,snapshot,action/actions) 执行单步或批量动作并返回更新后的 snapshot。" +
			"支持的 action：click/double_click/right_click/hover(element|x,y)、drag(element|x,y,toX,toY)、paste_text(element?,text,replace?,submit?，推荐用于中文和 Electron 输入框)、set_value(element,text)、type(element?,text,replace?,submit?)、press(key 如 return/cmd+a)、menu(menuPath)、scroll(direction,element?)、wait(waitMs)。coordSpace 支持 window / screenshot / normalized（0–1000 归一化，x 横向 y 纵向）。" +
			"desktop_apps 列应用，desktop_windows 列窗口，desktop_stop 停止队列，calculator_add(left,right) 原生计算器。" +
			"持久化 JS REPL（Code-as-Action，减少多轮往返与 Token）：js(code,timeoutMs?) 在持久化沙箱会话中执行 JS（预加载 wb.desktop/wb.browser/wb.files/wb.http/wb.tasks/wb.write/wb.sleep/wb.findElement/wb.desktop.diff，变量跨轮保留），js_reset 重置会话。" +
			"插件 Skill 中心（零污染、跨账号共用）：skill_list(includeDisabled?)、skill_read(name)、skill_install(name?,url?,text?,overwrite?)、skill_toggle(name,enabled)、skill_delete(name)。" +
			EnabledSkillIndexSummary(d.cfg),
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
				"operation": map[string]any{
					"type": "string",
					"enum": []string{
						"list_allowed_files", "find_files", "grep_files", "read_allowed_file", "patch_file", "write_allowed_file",
						"list_tasks", "run_task", "run_command", "check_project",
						"http_request",
						"browser_read", "browser_use", "browser_observe",
						"desktop_apps", "desktop_windows", "desktop_open", "desktop_inspect", "desktop_action", "desktop_stop",
						"calculator_add",
						"js", "js_reset",
						"skill_list", "skill_read", "skill_install", "skill_toggle", "skill_delete",
					},
				},
				"directoryPath":   map[string]any{"type": "string", "description": "list_allowed_files/find_files/grep_files 的绝对目录或文件路径"},
				"filePath":        map[string]any{"type": "string", "description": "读取、局部编辑或写入的绝对文件路径"},
				"startLine":       map[string]any{"type": "number", "description": "read_allowed_file 起始行号（1-indexed）"},
				"endLine":         map[string]any{"type": "number", "description": "read_allowed_file 结束行号（1-indexed，含）"},
				"withLineNumbers": map[string]any{"type": "boolean", "description": "read_allowed_file 是否附带行号输出"},
				"oldText":         map[string]any{"type": "string", "description": "patch_file 要精确替换的原始文本块"},
				"newText":         map[string]any{"type": "string", "description": "patch_file 替换后的新文本块"},
				"replaceAll":      map[string]any{"type": "boolean", "description": "patch_file 是否替换所有命中项，默认 false"},
				"edits": map[string]any{
					"type":        "array",
					"description": "patch_file 批量局部编辑列表，每项含 oldText、newText、replaceAll?",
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
				"isRegex":         map[string]any{"type": "boolean", "description": "grep_files 是否将 query 作为正则表达式，默认 false"},
				"caseInsensitive": map[string]any{"type": "boolean", "description": "grep_files 是否忽略大小写，默认 false"},
				"filePattern":     map[string]any{"type": "string", "description": "grep_files 文件名 glob 过滤（如 *.go）"},
				"pattern":         map[string]any{"type": "string", "description": "find_files 文件名 glob 匹配模式（如 *.go）"},
				"maxResults":      map[string]any{"type": "number", "description": "grep_files/find_files 最大返回条数"},
				"maxDepth":        map[string]any{"type": "number", "description": "find_files 最大递归深度，默认 10"},
				"text":            map[string]any{"type": "string", "description": "文件正文、网页表单内容或桌面输入文本"},
				"overwrite":       map[string]any{"type": "boolean", "description": "明确允许覆盖已有文件，默认 false"},
				"taskName":      map[string]any{"type": "string", "description": "list_tasks 返回的已登记任务名"},
				"command":       map[string]any{"type": "string", "description": "run_command 要执行的 shell 命令（仅本机开启 permissions.fullAccess 时可用）"},
				"cwd":           map[string]any{"type": "string", "description": "run_command 的工作目录"},
				"timeoutMs":     map[string]any{"type": "number", "description": "run_command 超时时间（毫秒）"},
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"open", "click", "double_click", "right_click", "hover", "drag", "click_by_name", "fill", "press", "close", "stop", "snapshot", "tabs", "set_value", "type", "paste_text", "scroll", "menu", "wait", "wait_until_stable"},
					"description": "browser_use: open/click/fill/press/stop/close；browser_observe: snapshot/tabs；desktop_action: click/double_click/right_click/hover/drag/click_by_name/paste_text/set_value/type/press/menu/scroll/wait/wait_until_stable",
				},
				"actions": map[string]any{
					"type":        "array",
					"description": "desktop_action 连续动作列表，每项为包含 action 及对应字段的对象",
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
				"url":                map[string]any{"type": "string", "description": "http_request、browser_read 或 browser_use 的 HTTP(S) URL"},
				"method":             map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}, "description": "http_request 方法，默认 GET"},
				"headers":            map[string]any{"type": "object", "description": "http_request 请求头键值对"},
				"body":               map[string]any{"type": "string", "description": "http_request 请求体文本"},
				"maxBytes":           map[string]any{"type": "number", "description": "http_request 最大读取响应字节数（默认 65536，上限 524288）"},
				"selector":           map[string]any{"type": "string", "description": "网页快照的 @编号，用于点击、填写和按键"},
				"session":            map[string]any{"type": "string", "description": "之前浏览器操作返回的 session，首次打开省略"},
				"tab":                map[string]any{"type": "string", "description": "浏览器标签页 ID，默认 p1"},
				"key":                map[string]any{"type": "string", "description": "网页或桌面按键（支持 return/backspace/escape/cmd+a/cmd+v 等组合键）"},
				"left":               map[string]any{"type": "number", "description": "计算器加法的左操作数（0–999 整数）"},
				"right":              map[string]any{"type": "number", "description": "计算器加法的右操作数（0–999 整数）"},
				"app":                map[string]any{"type": "string", "description": "桌面应用名称（如 WorkBuddy、微信、TextEdit）或 Bundle ID"},
				"pid":                map[string]any{"type": "number", "description": "目标进程 PID"},
				"windowId":           map[string]any{"type": "number", "description": "目标窗口 CGWindowID（多窗口时用于明确选择）"},
				"snapshot":           map[string]any{"type": "string", "description": "最近一次 desktop_open/desktop_inspect/desktop_action 返回的 Snapshot ID"},
				"element":            map[string]any{"type": "string", "description": "桌面快照的 elem_编号"},
				"name":               map[string]any{"type": "string", "description": "click_by_name 的目标控件名称（支持模糊匹配）"},
				"menuPath":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "菜单路径，如 [\"File\", \"Save\"]"},
				"x":                  map[string]any{"type": "number", "description": "横向坐标（window 点 / screenshot 像素 / normalized 0–1000 横向）"},
				"y":                  map[string]any{"type": "number", "description": "纵向坐标（window 点 / screenshot 像素 / normalized 0–1000 纵向）"},
				"toX":                map[string]any{"type": "number", "description": "drag 动作的终点横向坐标（同 coordSpace）"},
				"toY":                map[string]any{"type": "number", "description": "drag 动作的终点纵向坐标（同 coordSpace）"},
				"coordSpace":         map[string]any{"type": "string", "enum": []string{"window", "screenshot", "normalized"}, "description": "坐标空间：window（点）、screenshot（像素）或 normalized（0–1000 归一化，x 横向 y 纵向）"},
				"forceCoordinate":    map[string]any{"type": "boolean", "description": "跳过 AXPress 强制使用坐标点击"},
				"replace":            map[string]any{"type": "boolean", "description": "paste_text/type 前先 Cmd+A 清空原内容，默认 false"},
				"submit":             map[string]any{"type": "boolean", "description": "paste_text/type 输入后自动按回车发送，默认 false"},
				"waitMs":             map[string]any{"type": "number", "description": "wait 动作等待毫秒数（50–5000，默认 300）"},
				"inspect":            map[string]any{"type": "boolean", "description": "desktop_open 打开后是否直接返回窗口快照与控件树，默认 true"},
				"query":              map[string]any{"type": "string", "description": "desktop_inspect 按名称/值/角色模糊筛选返回控件，或 grep_files 搜索文本"},
				"includeScreenshot":  map[string]any{"type": "boolean", "description": "是否附带目标窗口压缩截图（JPEG）"},
				"annotateScreenshot": map[string]any{"type": "boolean", "description": "是否在窗口截图上叠加 Set-of-Mark 红色数字编号框"},
				"imageMaxEdge":       map[string]any{"type": "number", "description": "返回截图长边最大像素（默认 1536，范围 256–4096）"},
				"includeOCR":         map[string]any{"type": "boolean", "description": "是否强制运行 macOS 原生 Vision OCR 识别窗口文字并生成可点击的 ocr_N 元素（AX 控件稀疏时自动触发）"},
				"confirmRisky":       map[string]any{"type": "boolean", "description": "明确确认执行支付、转账、永久删除等高危桌面操作，默认 false"},
				"diffOnly":           map[string]any{"type": "boolean", "description": "desktop_action 仅返回操作前后的控件树增量 Diff（added/removed/changed），省略完整 elements 列表以大幅节省 Token，默认 false"},
				"code":               map[string]any{"type": "string", "description": "js 操作要执行的 JavaScript 代码片段（持久化会话，预加载 wb.*）"},
				"direction":          map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}, "description": "桌面滚动方向"},
				"includeDisabled":    map[string]any{"type": "boolean", "description": "skill_list 是否包含已禁用的 Skill"},
				"enabled":            map[string]any{"type": "boolean", "description": "skill_toggle 启用或禁用状态"},
			},
		},
	}
}

func rejectUnknownKeys(op string, args map[string]any, allowed ...string) error {
	var extra []string
	for k := range args {
		if k == "operation" {
			continue
		}
		if !slices.Contains(allowed, k) {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return fmt.Errorf("操作 %s 不允许额外参数: %s", op, strings.Join(extra, ", "))
	}
	return nil
}

func requireNonEmptyString(op string, args map[string]any, key string) (string, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return "", fmt.Errorf("操作 %s 缺少必需参数 %s", op, key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("操作 %s 的参数 %s 必须是字符串", op, key)
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("操作 %s 的参数 %s 不能为空", op, key)
	}
	return s, nil
}

func requireString(op string, args map[string]any, key string) (string, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return "", fmt.Errorf("操作 %s 缺少必需参数 %s", op, key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("操作 %s 的参数 %s 必须是字符串", op, key)
	}
	return s, nil
}

func optionalString(op string, args map[string]any, key string) (string, bool, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("操作 %s 的参数 %s 必须是字符串", op, key)
	}
	return s, true, nil
}

func optionalBool(op string, args map[string]any, key string) (bool, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("操作 %s 的参数 %s 必须是布尔值", op, key)
	}
	return b, nil
}

func requireInt(op string, args map[string]any, key string) (int, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return 0, fmt.Errorf("操作 %s 缺少必需整数参数 %s", op, key)
	}
	n, ok := toExactInt(v)
	if !ok {
		return 0, fmt.Errorf("操作 %s 的参数 %s 必须是整数", op, key)
	}
	return n, nil
}

func optionalPositiveInt(op string, args map[string]any, key string) (*int, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return nil, nil
	}
	n, ok := toExactInt(v)
	if !ok || n <= 0 {
		return nil, fmt.Errorf("操作 %s 的参数 %s 必须是正整数", op, key)
	}
	return &n, nil
}

func optionalFloat(op string, args map[string]any, key string) (*float64, error) {
	v, exists := args[key]
	if !exists || v == nil {
		return nil, nil
	}
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("操作 %s 的参数 %s 必须是有效数字", op, key)
		}
		return &n, nil
	case int:
		f := float64(n)
		return &f, nil
	case int64:
		f := float64(n)
		return &f, nil
	default:
		return nil, fmt.Errorf("操作 %s 的参数 %s 必须是数字", op, key)
	}
}

func toExactInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func parseMenuPath(v any) ([]string, error) {
	arr, ok := v.([]any)
	if !ok {
		if sArr, ok2 := v.([]string); ok2 {
			return sArr, nil
		}
		return nil, fmt.Errorf("menuPath 必须是字符串数组")
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("menuPath 元素必须是非空字符串")
		}
		out = append(out, s)
	}
	return out, nil
}

func parseDesktopStep(op string, args map[string]any) (desktopActionStep, error) {
	action, err := requireNonEmptyString(op, args, "action")
	if err != nil {
		return desktopActionStep{}, err
	}
	step := desktopActionStep{Action: action}
	step.Element, _, err = optionalString(op, args, "element")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.Name, _, err = optionalString(op, args, "name")
	if err != nil {
		return desktopActionStep{}, err
	}
	if t, hasT, err := optionalString(op, args, "text"); err != nil {
		return desktopActionStep{}, err
	} else if hasT {
		step.Text = &t
	}
	step.Key, _, err = optionalString(op, args, "key")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.Direction, _, err = optionalString(op, args, "direction")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.X, err = optionalFloat(op, args, "x")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.Y, err = optionalFloat(op, args, "y")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.ToX, err = optionalFloat(op, args, "toX")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.ToY, err = optionalFloat(op, args, "toY")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.CoordSpace, _, err = optionalString(op, args, "coordSpace")
	if err != nil {
		return desktopActionStep{}, err
	}
	if step.CoordSpace != "" && !slices.Contains([]string{"window", "screenshot", "normalized"}, step.CoordSpace) {
		return desktopActionStep{}, fmt.Errorf("coordSpace 必须是 window、screenshot 或 normalized")
	}
	step.ForceCoordinate, err = optionalBool(op, args, "forceCoordinate")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.Replace, err = optionalBool(op, args, "replace")
	if err != nil {
		return desktopActionStep{}, err
	}
	step.Submit, err = optionalBool(op, args, "submit")
	if err != nil {
		return desktopActionStep{}, err
	}
	if waitPtr, err := optionalPositiveInt(op, args, "waitMs"); err != nil {
		return desktopActionStep{}, err
	} else if waitPtr != nil {
		step.WaitMs = *waitPtr
	}
	if toPtr, err := optionalPositiveInt(op, args, "timeoutMs"); err != nil {
		return desktopActionStep{}, err
	} else if toPtr != nil {
		step.TimeoutMs = *toPtr
	}
	if mpRaw, ok := args["menuPath"]; ok && mpRaw != nil {
		step.MenuPath, err = parseMenuPath(mpRaw)
		if err != nil {
			return desktopActionStep{}, err
		}
	}

	switch action {
	case "click", "double_click", "right_click", "hover":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "element", "x", "y", "coordSpace", "forceCoordinate", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if step.Element == "" && (step.X == nil || step.Y == nil) {
			return desktopActionStep{}, fmt.Errorf("%s 需要 element 或 x, y 坐标", action)
		}
	case "drag":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "element", "x", "y", "toX", "toY", "coordSpace", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if step.Element == "" && (step.X == nil || step.Y == nil) {
			return desktopActionStep{}, fmt.Errorf("drag 需要起点 element 或 x, y 坐标")
		}
		if step.ToX == nil || step.ToY == nil {
			return desktopActionStep{}, fmt.Errorf("drag 需要终点 toX, toY 坐标")
		}
	case "click_by_name":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "name", "forceCoordinate", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if strings.TrimSpace(step.Name) == "" {
			return desktopActionStep{}, fmt.Errorf("click_by_name 需要 name")
		}
	case "set_value":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "element", "text", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if step.Element == "" || step.Text == nil {
			return desktopActionStep{}, fmt.Errorf("set_value 需要 element 和 text")
		}
	case "type", "paste_text":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "element", "text", "replace", "submit", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if step.Text == nil {
			return desktopActionStep{}, fmt.Errorf("%s 需要 text", action)
		}
	case "press":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "key", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if step.Key == "" {
			return desktopActionStep{}, fmt.Errorf("press 需要 key")
		}
	case "menu":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "menuPath", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if len(step.MenuPath) == 0 {
			return desktopActionStep{}, fmt.Errorf("menu 需要 menuPath")
		}
	case "scroll":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "direction", "element", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
		if !slices.Contains([]string{"up", "down", "left", "right"}, step.Direction) {
			return desktopActionStep{}, fmt.Errorf("scroll 的 direction 必须是 up/down/left/right")
		}
	case "wait":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "waitMs", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
	case "wait_until_stable":
		if err := rejectUnknownKeys(op, args, "app", "snapshot", "action", "timeoutMs", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly"); err != nil {
			return desktopActionStep{}, err
		}
	default:
		return desktopActionStep{}, fmt.Errorf("desktop_action 不支持的 action: %s（支持 click/double_click/right_click/hover/drag/click_by_name/paste_text/set_value/type/press/menu/scroll/wait/wait_until_stable）", action)
	}
	return step, nil
}

// Execute strictly validates per-operation fields & types before dispatching.
func (d *Dispatcher) Execute(ctx context.Context, args map[string]any) mcp.CallToolResult {
	if args == nil {
		return mcp.ErrorResult("缺少必需参数 operation。")
	}
	opRaw, exists := args["operation"]
	if !exists || opRaw == nil {
		return mcp.ErrorResult("缺少必需参数 operation。")
	}
	op, ok := opRaw.(string)
	if !ok || strings.TrimSpace(op) == "" {
		return mcp.ErrorResult("参数 operation 必须是非空字符串。")
	}

	if d.cfg.DesktopExecution == "worker" && isDesktopOperation(op) {
		return d.remoteDesktop(ctx, args)
	}

	switch op {
	case "list_allowed_files":
		if err := rejectUnknownKeys(op, args, "directoryPath"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		dir, err := requireNonEmptyString(op, args, "directoryPath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.listAllowedFiles(dir)

	case "find_files":
		if err := rejectUnknownKeys(op, args, "directoryPath", "pattern", "maxResults", "maxDepth"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		dir, err := requireNonEmptyString(op, args, "directoryPath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		pattern, _, err := optionalString(op, args, "pattern")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxResPtr, err := optionalPositiveInt(op, args, "maxResults")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxDepthPtr, err := optionalPositiveInt(op, args, "maxDepth")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxRes, maxDepth := 0, 0
		if maxResPtr != nil {
			maxRes = *maxResPtr
		}
		if maxDepthPtr != nil {
			maxDepth = *maxDepthPtr
		}
		return d.findFiles(dir, pattern, maxRes, maxDepth)

	case "grep_files":
		if err := rejectUnknownKeys(op, args, "directoryPath", "query", "isRegex", "caseInsensitive", "filePattern", "maxResults"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		dir, err := requireNonEmptyString(op, args, "directoryPath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		query, err := requireNonEmptyString(op, args, "query")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		isRegex, err := optionalBool(op, args, "isRegex")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		caseInsensitive, err := optionalBool(op, args, "caseInsensitive")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		filePattern, _, err := optionalString(op, args, "filePattern")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxResPtr, err := optionalPositiveInt(op, args, "maxResults")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxRes := 0
		if maxResPtr != nil {
			maxRes = *maxResPtr
		}
		return d.grepFiles(dir, query, isRegex, caseInsensitive, filePattern, maxRes)

	case "read_allowed_file":
		if err := rejectUnknownKeys(op, args, "filePath", "startLine", "endLine", "withLineNumbers"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		fp, err := requireNonEmptyString(op, args, "filePath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		startLine, err := optionalPositiveInt(op, args, "startLine")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		endLine, err := optionalPositiveInt(op, args, "endLine")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		withLineNumbers, err := optionalBool(op, args, "withLineNumbers")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.readAllowedFile(fp, startLine, endLine, withLineNumbers)

	case "patch_file":
		if err := rejectUnknownKeys(op, args, "filePath", "oldText", "newText", "replaceAll", "edits"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		fp, err := requireNonEmptyString(op, args, "filePath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		edits, err := parsePatchEdits(op, args)
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.patchFile(fp, edits)

	case "write_allowed_file":
		if err := rejectUnknownKeys(op, args, "filePath", "text", "overwrite"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		fp, err := requireNonEmptyString(op, args, "filePath")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		text, err := requireString(op, args, "text")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		overwrite, err := optionalBool(op, args, "overwrite")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.writeAllowedFile(fp, text, overwrite)

	case "list_tasks":
		if err := rejectUnknownKeys(op, args); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.listTasks()

	case "run_task":
		if err := rejectUnknownKeys(op, args, "taskName"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		name, err := requireNonEmptyString(op, args, "taskName")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.runTask(ctx, name)

	case "run_command":
		if err := rejectUnknownKeys(op, args, "command", "cwd", "timeoutMs"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		cmd, err := requireNonEmptyString(op, args, "command")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		cwd, _, err := optionalString(op, args, "cwd")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		timeoutPtr, err := optionalPositiveInt(op, args, "timeoutMs")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		timeoutMs := 30000
		if timeoutPtr != nil {
			timeoutMs = *timeoutPtr
		}
		return d.runCommand(ctx, cmd, cwd, timeoutMs)

	case "check_project":
		if err := rejectUnknownKeys(op, args); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		check := d.cfg.ProjectCheck
		if check == nil {
			return mcp.ErrorResult("本机还没有预设项目检查。可以用 list_tasks 查询已登记的任务。")
		}
		scriptRes := d.runTask(ctx, check.TaskName)
		if check.DocumentationURL == "" {
			return scriptRes
		}
		pageRes := d.browserRead(ctx, check.DocumentationURL)
		content := make([]mcp.ContentItem, 0, len(scriptRes.Content)+len(pageRes.Content)+2)
		content = append(content, mcp.ContentItem{Type: "text", Text: "项目检查脚本结果"})
		content = append(content, scriptRes.Content...)
		content = append(content, mcp.ContentItem{Type: "text", Text: "已配置的参考文档"})
		content = append(content, pageRes.Content...)
		return mcp.CallToolResult{
			IsError: scriptRes.IsError || pageRes.IsError,
			Content: content,
		}

	case "http_request":
		if err := rejectUnknownKeys(op, args, "url", "method", "headers", "body", "timeoutMs", "maxBytes"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		rawURL, err := requireNonEmptyString(op, args, "url")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		method, _, err := optionalString(op, args, "method")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		body, _, err := optionalString(op, args, "body")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		timeoutPtr, err := optionalPositiveInt(op, args, "timeoutMs")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		maxBytesPtr, err := optionalPositiveInt(op, args, "maxBytes")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		var headers map[string]string
		if rawHdr, exists := args["headers"]; exists && rawHdr != nil {
			hdrMap, ok := rawHdr.(map[string]any)
			if !ok {
				return mcp.ErrorResult("操作 http_request 的参数 headers 必须是字符串键值对对象")
			}
			headers = make(map[string]string, len(hdrMap))
			for k, v := range hdrMap {
				s, ok := v.(string)
				if !ok {
					return mcp.ErrorResult(fmt.Sprintf("操作 http_request 的 headers.%s 必须是字符串", k))
				}
				headers[k] = s
			}
		}
		timeoutMs, maxBytes := 0, 0
		if timeoutPtr != nil {
			timeoutMs = *timeoutPtr
		}
		if maxBytesPtr != nil {
			maxBytes = *maxBytesPtr
		}
		return d.httpRequest(ctx, rawURL, method, headers, body, timeoutMs, maxBytes)

	case "browser_read":
		if err := rejectUnknownKeys(op, args, "url"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		rawURL, err := requireNonEmptyString(op, args, "url")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.browserRead(ctx, rawURL)

	case "browser_use":
		action, err := requireNonEmptyString(op, args, "action")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		session, _, err := optionalString(op, args, "session")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		tab, _, err := optionalString(op, args, "tab")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		in := browserInput{Action: action}
		switch action {
		case "open":
			if err := rejectUnknownKeys(op, args, "action", "url", "session", "tab"); err != nil {
				return mcp.ErrorResult(err.Error())
			}
			in.URL, err = requireNonEmptyString(op, args, "url")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
		case "click":
			if err := rejectUnknownKeys(op, args, "action", "selector", "session", "tab"); err != nil {
				return mcp.ErrorResult(err.Error())
			}
			if session == "" {
				return mcp.ErrorResult("请传回上一次浏览器调用返回的 session。")
			}
			in.Selector, err = requireNonEmptyString(op, args, "selector")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
		case "fill":
			if err := rejectUnknownKeys(op, args, "action", "selector", "text", "session", "tab"); err != nil {
				return mcp.ErrorResult(err.Error())
			}
			if session == "" {
				return mcp.ErrorResult("请传回上一次浏览器调用返回的 session。")
			}
			in.Selector, err = requireNonEmptyString(op, args, "selector")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
			in.Text, err = requireString(op, args, "text")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
		case "press":
			if err := rejectUnknownKeys(op, args, "action", "selector", "key", "session", "tab"); err != nil {
				return mcp.ErrorResult(err.Error())
			}
			if session == "" {
				return mcp.ErrorResult("请传回上一次浏览器调用返回的 session。")
			}
			in.Selector, err = requireNonEmptyString(op, args, "selector")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
			in.Key, err = requireNonEmptyString(op, args, "key")
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
		case "close", "stop":
			if err := rejectUnknownKeys(op, args, "action", "session", "tab"); err != nil {
				return mcp.ErrorResult(err.Error())
			}
			if session == "" {
				return mcp.ErrorResult("请传回上一次浏览器调用返回的 session。")
			}
		default:
			return mcp.ErrorResult(fmt.Sprintf("browser_use 不支持的 action: %s（仅支持 open/click/fill/press/stop/close）", action))
		}
		return d.browserExec(ctx, in, session, tab, false)

	case "browser_observe":
		if err := rejectUnknownKeys(op, args, "action", "session", "tab"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		action, err := requireNonEmptyString(op, args, "action")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		if action != "snapshot" && action != "tabs" {
			return mcp.ErrorResult("browser_observe 仅支持 action=snapshot 或 tabs。")
		}
		session, err := requireNonEmptyString(op, args, "session")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		tab, _, err := optionalString(op, args, "tab")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.browserExec(ctx, browserInput{Action: action}, session, tab, false)

	case "desktop_apps":
		if err := rejectUnknownKeys(op, args); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.desktopApps()

	case "desktop_windows":
		if err := rejectUnknownKeys(op, args, "app", "pid"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		app, _, err := optionalString(op, args, "app")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		pidPtr, err := optionalPositiveInt(op, args, "pid")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.desktopWindows(app, pidPtr)

	case "desktop_open":
		if err := rejectUnknownKeys(op, args, "app", "inspect"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		app, err := requireNonEmptyString(op, args, "app")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		inspect := true
		if rawInspect, exists := args["inspect"]; exists && rawInspect != nil {
			b, ok := rawInspect.(bool)
			if !ok {
				return mcp.ErrorResult("操作 desktop_open 的参数 inspect 必须是布尔值")
			}
			inspect = b
		}
		return d.desktopOpen(ctx, app, inspect)

	case "desktop_inspect":
		if err := rejectUnknownKeys(op, args, "app", "pid", "windowId", "query", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "includeOCR"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		app, err := requireNonEmptyString(op, args, "app")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		pidPtr, err := optionalPositiveInt(op, args, "pid")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		winPtr, err := optionalPositiveInt(op, args, "windowId")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		var winID uint32
		if winPtr != nil {
			winID = uint32(*winPtr)
		}
		query, _, err := optionalString(op, args, "query")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		includeShot, err := optionalBool(op, args, "includeScreenshot")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		annotateShot, err := optionalBool(op, args, "annotateScreenshot")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		imageMaxEdgePtr, err := optionalPositiveInt(op, args, "imageMaxEdge")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		imageMaxEdge := 0
		if imageMaxEdgePtr != nil {
			imageMaxEdge = *imageMaxEdgePtr
		}
		includeOCR, err := optionalBool(op, args, "includeOCR")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.desktopInspect(ctx, app, pidPtr, winID, includeShot, annotateShot, includeOCR, query, imageMaxEdge)

	case "desktop_action":
		if err := rejectUnknownKeys(op, args,
			"app", "snapshot", "action", "actions", "element", "name", "text", "key",
			"direction", "menuPath", "x", "y", "toX", "toY", "coordSpace", "forceCoordinate",
			"replace", "submit", "waitMs", "timeoutMs", "includeScreenshot", "annotateScreenshot", "imageMaxEdge", "confirmRisky", "diffOnly",
		); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		app, err := requireNonEmptyString(op, args, "app")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		snapshot, err := requireNonEmptyString(op, args, "snapshot")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		includeShot, err := optionalBool(op, args, "includeScreenshot")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		annotateShot, err := optionalBool(op, args, "annotateScreenshot")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		imageMaxEdgePtr, err := optionalPositiveInt(op, args, "imageMaxEdge")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		imageMaxEdge := 0
		if imageMaxEdgePtr != nil {
			imageMaxEdge = *imageMaxEdgePtr
		}
		confirmRisky, err := optionalBool(op, args, "confirmRisky")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		diffOnly, err := optionalBool(op, args, "diffOnly")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}

		var steps []desktopActionStep
		if rawActions, hasBatch := args["actions"]; hasBatch && rawActions != nil {
			arr, ok := rawActions.([]any)
			if !ok || len(arr) == 0 {
				return mcp.ErrorResult("actions 必须是非空数组。")
			}
			for idx, rawItem := range arr {
				m, ok := rawItem.(map[string]any)
				if !ok {
					return mcp.ErrorResult(fmt.Sprintf("actions[%d] 必须是对象", idx))
				}
				step, err := parseDesktopStep(op, m)
				if err != nil {
					return mcp.ErrorResult(fmt.Sprintf("actions[%d]: %v", idx, err))
				}
				steps = append(steps, step)
			}
		} else {
			step, err := parseDesktopStep(op, args)
			if err != nil {
				return mcp.ErrorResult(err.Error())
			}
			steps = append(steps, step)
		}

		return d.desktopActionBatch(ctx, desktopActionRequest{
			App:                app,
			Snapshot:           snapshot,
			Steps:              steps,
			IncludeScreenshot:  includeShot,
			AnnotateScreenshot: annotateShot,
			ImageMaxEdge:       imageMaxEdge,
			ConfirmRisky:       confirmRisky,
			DiffOnly:           diffOnly,
		})

	case "desktop_stop":
		if err := rejectUnknownKeys(op, args); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.desktopStop()

	case "calculator_add":
		if err := rejectUnknownKeys(op, args, "left", "right"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		left, err := requireInt(op, args, "left")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		right, err := requireInt(op, args, "right")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.calculatorAdd(ctx, left, right)

	case "skill_list":
		if err := rejectUnknownKeys(op, args, "includeDisabled"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.skillList(args)

	case "skill_read":
		if err := rejectUnknownKeys(op, args, "name"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.skillRead(args)

	case "skill_install":
		if err := rejectUnknownKeys(op, args, "name", "url", "text", "overwrite"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.skillInstall(ctx, args)

	case "skill_toggle":
		if err := rejectUnknownKeys(op, args, "name", "enabled"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.skillToggle(args)

	case "js":
		if err := rejectUnknownKeys(op, args, "code", "timeoutMs"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		code, err := requireNonEmptyString(op, args, "code")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		timeoutPtr, err := optionalPositiveInt(op, args, "timeoutMs")
		if err != nil {
			return mcp.ErrorResult(err.Error())
		}
		timeoutMs := 0
		if timeoutPtr != nil {
			timeoutMs = *timeoutPtr
		}
		return d.evalJS(ctx, code, timeoutMs)

	case "js_reset":
		if err := rejectUnknownKeys(op, args); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.resetJS()

	case "skill_delete":
		if err := rejectUnknownKeys(op, args, "name"); err != nil {
			return mcp.ErrorResult(err.Error())
		}
		return d.skillDelete(args)

	default:
		return mcp.ErrorResult(fmt.Sprintf("未知操作: %s", op))
	}
}
