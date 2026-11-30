package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

const (
	maxOutputChars       = 16000
	maxCommandBufferByte = 512 * 1024
)

// limitedBuffer caps captured stdout/stderr bytes in memory to prevent OOM on noisy commands.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	total := len(p)
	remain := l.limit - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			l.buf.Write(p[:remain])
			l.truncated = true
		} else {
			l.buf.Write(p)
		}
	} else if len(p) > 0 {
		l.truncated = true
	}
	return total, nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return fmt.Sprintf("%s\n... [输出已截断，共 %d 字符]", string(runes[:limit]), len(runes))
}

func expandHomePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func (d *Dispatcher) listTasks() mcp.CallToolResult {
	start := time.Now()
	type taskSummary struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Cwd         string `json:"cwd"`
		TimeoutMs   int    `json:"timeoutMs"`
	}
	names := make([]string, 0, len(d.cfg.Tasks))
	for name := range d.cfg.Tasks {
		names = append(names, name)
	}
	sort.Strings(names)

	items := make([]taskSummary, 0, len(names))
	for _, name := range names {
		t := d.cfg.Tasks[name]
		items = append(items, taskSummary{
			Name:        name,
			Description: t.Description,
			Cwd:         t.Cwd,
			TimeoutMs:   t.TimeoutMs,
		})
	}
	raw, _ := json.Marshal(items)
	d.audit.Log("list_tasks", map[string]any{}, true, start, "")
	return mcp.TextResult(string(raw))
}

func minimalTaskEnv() []string {
	keys := []string{"HOME", "PATH", "LANG"}
	if runtime.GOOS == "windows" {
		keys = []string{"USERPROFILE", "HOME", "PATH", "SYSTEMROOT", "COMSPEC", "TEMP", "TMP", "PATHEXT"}
	}
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func (d *Dispatcher) runTask(ctx context.Context, taskName string) mcp.CallToolResult {
	start := time.Now()
	args := map[string]any{"taskName": taskName, "fullAccess": d.cfg.Permissions.FullAccess}
	task, ok := d.cfg.Tasks[taskName]
	if !ok {
		msg := fmt.Sprintf("未找到已登记的任务: %s", taskName)
		d.audit.Log("run_task", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	var (
		safeCwd string
		err     error
	)
	if d.cfg.Permissions.FullAccess {
		safeCwd, err = config.ResolveFullAccessPath(task.Cwd)
	} else {
		allowed := append(append([]string{}, d.cfg.AllowedDirectories...), d.cfg.WritableDirectories...)
		safeCwd, err = config.ResolveAllowedPath(task.Cwd, allowed)
	}
	if err != nil {
		msg := fmt.Sprintf("任务执行失败: %v", err)
		d.audit.Log("run_task", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(task.TimeoutMs)*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(runCtx, task.Command, task.Args...)
	cmd.Dir = safeCwd
	cmd.Env = minimalTaskEnv()

	stdout := newLimitedBuffer(maxCommandBufferByte)
	stderr := newLimitedBuffer(maxCommandBufferByte)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
		msg := fmt.Sprintf("任务执行失败: %v", err)
		if timedOut {
			msg = fmt.Sprintf("任务执行超时（>%dms）: %s", task.TimeoutMs, taskName)
		} else if s := strings.TrimSpace(stderr.String()); s != "" {
			msg = fmt.Sprintf("任务执行失败: %v (%s)", err, truncateRunes(s, 1500))
		}
		d.audit.Log("run_task", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	resMap := map[string]any{
		"taskName":   taskName,
		"exitCode":   0,
		"durationMs": time.Since(start).Milliseconds(),
		"stdout":     truncateRunes(strings.TrimSpace(stdout.String()), maxOutputChars),
		"stderr":     truncateRunes(strings.TrimSpace(stderr.String()), maxOutputChars),
	}
	if stdout.truncated || stderr.truncated {
		resMap["truncated"] = true
	}
	payload, _ := json.Marshal(resMap)
	d.audit.Log("run_task", args, true, start, "")
	return mcp.TextResult(string(payload))
}

func (d *Dispatcher) runCommand(ctx context.Context, command, cwd string, timeoutMs int) mcp.CallToolResult {
	start := time.Now()
	args := map[string]any{"command": command, "cwd": cwd, "fullAccess": d.cfg.Permissions.FullAccess}

	if !d.cfg.Permissions.FullAccess {
		msg := "run_command 需要本机 config.json 开启 permissions.fullAccess（聊天文本或工具参数不能自行开启该权限）。"
		d.audit.Log("run_command", args, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	if cwd == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cwd = home
		} else {
			cwd = d.cfg.RootDir
		}
	} else {
		cwd = expandHomePath(cwd)
	}
	safeCwd, err := config.ResolveFullAccessPath(cwd)
	if err != nil {
		d.audit.Log("run_command", args, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	if timeoutMs <= 0 {
		timeoutMs = 30000
	}
	if timeoutMs > 300000 {
		timeoutMs = 300000
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	shell := "/bin/bash"
	shellArgs := []string{"-lc", command}
	if runtime.GOOS == "windows" {
		shell = "cmd.exe"
		shellArgs = []string{"/C", command}
	}

	cmd := exec.CommandContext(runCtx, shell, shellArgs...)
	cmd.Dir = safeCwd
	cmd.Env = os.Environ()

	stdout := newLimitedBuffer(maxCommandBufferByte)
	stderr := newLimitedBuffer(maxCommandBufferByte)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	exitCode := 0
	if runErr != nil {
		if timedOut {
			exitCode = -1
		} else if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}

	resMap := map[string]any{
		"command":    command,
		"cwd":        safeCwd,
		"exitCode":   exitCode,
		"durationMs": time.Since(start).Milliseconds(),
		"stdout":     truncateRunes(strings.TrimSpace(stdout.String()), maxOutputChars),
		"stderr":     truncateRunes(strings.TrimSpace(stderr.String()), maxOutputChars),
	}
	if timedOut {
		resMap["timedOut"] = true
	}
	if stdout.truncated || stderr.truncated {
		resMap["truncated"] = true
	}
	payload, _ := json.Marshal(resMap)

	if runErr != nil {
		errLog := runErr.Error()
		if timedOut {
			errLog = fmt.Sprintf("命令执行超时（>%dms）", timeoutMs)
		}
		d.audit.Log("run_command", args, false, start, errLog)
		return mcp.CallToolResult{
			IsError: true,
			Content: []mcp.ContentItem{{Type: "text", Text: string(payload)}},
		}
	}

	d.audit.Log("run_command", args, true, start, "")
	return mcp.TextResult(string(payload))
}
