//go:build !darwin

package tools

import (
	"context"
	"fmt"
	"runtime"

	"tether/internal/mcp"
)

type replState struct{}

func (d *Dispatcher) evalJS(_ context.Context, _ string, _ int) mcp.CallToolResult {
	return mcp.ErrorResult(fmt.Sprintf("内置 JavaScriptCore 持久化 REPL 当前仅支持 macOS（当前平台：%s/%s）。", runtime.GOOS, runtime.GOARCH))
}

func (d *Dispatcher) resetJS() mcp.CallToolResult {
	return mcp.ErrorResult(fmt.Sprintf("内置 JavaScriptCore 持久化 REPL 当前仅支持 macOS（当前平台：%s/%s）。", runtime.GOOS, runtime.GOARCH))
}
