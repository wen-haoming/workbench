//go:build !darwin

package tools

import (
	"context"
	"fmt"
	"runtime"

	"tether/internal/mcp"
)

type desktopState struct{}

type desktopActionStep struct {
	Action          string   `json:"action"`
	Element         string   `json:"element,omitempty"`
	Name            string   `json:"name,omitempty"`
	Text            *string  `json:"text,omitempty"`
	Key             string   `json:"key,omitempty"`
	Direction       string   `json:"direction,omitempty"`
	MenuPath        []string `json:"menuPath,omitempty"`
	X               *float64 `json:"x,omitempty"`
	Y               *float64 `json:"y,omitempty"`
	ToX             *float64 `json:"toX,omitempty"`
	ToY             *float64 `json:"toY,omitempty"`
	CoordSpace      string   `json:"coordSpace,omitempty"`
	ForceCoordinate bool     `json:"forceCoordinate,omitempty"`
	Replace         bool     `json:"replace,omitempty"`
	Submit          bool     `json:"submit,omitempty"`
	WaitMs          int      `json:"waitMs,omitempty"`
	TimeoutMs       int      `json:"timeoutMs,omitempty"`
}

type desktopActionRequest struct {
	App                string              `json:"app"`
	Snapshot           string              `json:"snapshot"`
	Steps              []desktopActionStep `json:"steps"`
	IncludeScreenshot  bool                `json:"includeScreenshot,omitempty"`
	AnnotateScreenshot bool                `json:"annotateScreenshot,omitempty"`
	ImageMaxEdge       int                 `json:"imageMaxEdge,omitempty"`
	ConfirmRisky       bool                `json:"confirmRisky,omitempty"`
	DiffOnly           bool                `json:"diffOnly,omitempty"`
}

func unsupportedDesktopMsg() string {
	return fmt.Sprintf("桌面应用控件与原生计算器操作当前仅支持 macOS（当前平台：%s/%s）；文件、脚本、项目检查与网页查证不受影响。", runtime.GOOS, runtime.GOARCH)
}

func (d *Dispatcher) desktopApps() mcp.CallToolResult {
	return mcp.TextResult("[]")
}

func (d *Dispatcher) desktopWindows(_ string, _ *int) mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}

func (d *Dispatcher) desktopOpen(_ context.Context, _ string, _ bool) mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}

func (d *Dispatcher) desktopInspect(_ context.Context, _ string, _ *int, _ uint32, _, _, _ bool, _ string, _ int) mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}

func (d *Dispatcher) desktopActionBatch(_ context.Context, _ desktopActionRequest) mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}

func (d *Dispatcher) desktopStop() mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}

func (d *Dispatcher) calculatorAdd(_ context.Context, _, _ int) mcp.CallToolResult {
	return mcp.ErrorResult(unsupportedDesktopMsg())
}
