package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/mcp"
	"tether/internal/tools"
)

func setupTestEnvWithPerms(t *testing.T, perms config.PermissionsConfig) (*tools.Dispatcher, string, string) {
	t.Helper()
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}

	taskCmd := "/bin/echo"
	taskArgs := []string{"hello-workbench"}
	if runtime.GOOS == "windows" {
		taskCmd = `C:\Windows\System32\cmd.exe`
		taskArgs = []string{"/c", "echo", "hello-workbench"}
	}

	logPath := filepath.Join(tmp, "logs", "audit.jsonl")
	cfgData := map[string]any{
		"allowedDirectories":  []string{workDir},
		"writableDirectories": []string{workDir},
		"desktopApplications": []string{"com.apple.TextEdit"},
		"permissions":         perms,
		"logFile":             logPath,
		"maxReadBytes":        4096,
		"tasks": map[string]any{
			"hello": map[string]any{
				"description": "Echo test",
				"command":     taskCmd,
				"args":        taskArgs,
				"cwd":         workDir,
				"timeoutMs":   5000,
			},
		},
	}
	raw, _ := json.Marshal(cfgData)
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}
	logger, err := audit.New(cfg.LogFile)
	if err != nil {
		t.Fatalf("audit.New failed: %v", err)
	}
	return tools.NewDispatcher(cfg, logger), workDir, logPath
}

func setupTestEnv(t *testing.T) (*tools.Dispatcher, string) {
	d, workDir, _ := setupTestEnvWithPerms(t, config.PermissionsConfig{})
	return d, workDir
}

func TestFilesAllowlistAndWriteRead(t *testing.T) {
	d, workDir, logPath := setupTestEnvWithPerms(t, config.PermissionsConfig{})
	ctx := context.Background()

	target := filepath.Join(workDir, "note.txt")
	res := d.Execute(ctx, map[string]any{
		"operation": "write_allowed_file",
		"filePath":  target,
		"text":      "super-secret-body",
	})
	if res.IsError {
		t.Fatalf("expected write success, got error: %v", res.Content)
	}

	// Audit log must redact text content.
	auditRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(auditRaw), "super-secret-body") {
		t.Fatalf("audit log leaked raw text content: %s", string(auditRaw))
	}

	// Overwrite without flag should fail.
	res = d.Execute(ctx, map[string]any{
		"operation": "write_allowed_file",
		"filePath":  target,
		"text":      "v2",
	})
	if !res.IsError {
		t.Fatalf("expected overwrite protection error")
	}

	// Overwrite with flag should succeed.
	res = d.Execute(ctx, map[string]any{
		"operation": "write_allowed_file",
		"filePath":  target,
		"text":      "v2",
		"overwrite": true,
	})
	if res.IsError {
		t.Fatalf("expected overwrite success, got: %v", res.Content)
	}

	// Read back.
	res = d.Execute(ctx, map[string]any{
		"operation": "read_allowed_file",
		"filePath":  target,
	})
	if res.IsError || res.Content[0].Text != "v2" {
		t.Fatalf("unexpected read result: %+v", res)
	}

	// Disallowed path outside allowlist must fail when fullAccess=false.
	res = d.Execute(ctx, map[string]any{
		"operation":     "list_allowed_files",
		"directoryPath": filepath.Dir(workDir),
	})
	if !res.IsError {
		t.Fatalf("expected allowlist rejection for parent dir")
	}

	// run_command must fail when fullAccess=false.
	res = d.Execute(ctx, map[string]any{
		"operation": "run_command",
		"command":   "echo hi",
	})
	if !res.IsError {
		t.Fatalf("expected run_command rejection when fullAccess=false")
	}
}

func TestFullAccessFilesAndCommand(t *testing.T) {
	d, workDir, _ := setupTestEnvWithPerms(t, config.PermissionsConfig{FullAccess: true})
	ctx := context.Background()

	outsideDir := filepath.Dir(workDir)
	res := d.Execute(ctx, map[string]any{
		"operation":     "list_allowed_files",
		"directoryPath": outsideDir,
	})
	if res.IsError {
		t.Fatalf("expected outside dir list success in fullAccess mode, got: %v", res.Content)
	}

	outsideFile := filepath.Join(outsideDir, "outside.txt")
	res = d.Execute(ctx, map[string]any{
		"operation": "write_allowed_file",
		"filePath":  outsideFile,
		"text":      "full-access-ok",
	})
	if res.IsError {
		t.Fatalf("expected outside write success in fullAccess mode, got: %v", res.Content)
	}

	res = d.Execute(ctx, map[string]any{
		"operation": "run_command",
		"command":   "echo full-cmd-ok",
		"cwd":       outsideDir,
	})
	if res.IsError || !strings.Contains(res.Content[0].Text, "full-cmd-ok") {
		t.Fatalf("expected run_command success in fullAccess mode, got: %+v", res)
	}
}

func TestTasksAndMCPServerProtocol(t *testing.T) {
	d, _ := setupTestEnv(t)
	srv := mcp.NewServer("Workbench", "0.3.0-workbench")
	srv.RegisterTool(d.ToolDefinition(), d.Execute)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"workbench","arguments":{"operation":"run_task","taskName":"hello"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses (notification has none), got %d:\n%s", len(lines), out.String())
	}
	byID := map[int]string{}
	for _, line := range lines {
		var hdr struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &hdr); err != nil {
			t.Fatalf("unmarshal response line failed: %v (%s)", err, line)
		}
		byID[hdr.ID] = line
	}
	if !strings.Contains(byID[2], `"name":"workbench"`) {
		t.Fatalf("tools/list did not expose workbench tool: %s", byID[2])
	}
	if !strings.Contains(byID[3], "hello-workbench") {
		t.Fatalf("tools/call run_task output missing expected text: %s", byID[3])
	}
	if byID[4] == "" {
		t.Fatalf("missing ping response (id 4): %s", out.String())
	}
}

func TestStrictValidationAdditionalPropertiesAndTypes(t *testing.T) {
	d, workDir := setupTestEnv(t)
	ctx := context.Background()

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "run_task rejects extra property",
			args: map[string]any{"operation": "run_task", "taskName": "hello", "extra": "nope"},
			want: "不允许额外参数",
		},
		{
			name: "run_task rejects cross-operation property",
			args: map[string]any{"operation": "run_task", "taskName": "hello", "url": "https://example.com"},
			want: "不允许额外参数",
		},
		{
			name: "run_task rejects wrong type",
			args: map[string]any{"operation": "run_task", "taskName": 123},
			want: "必须是字符串",
		},
		{
			name: "list_tasks rejects extra property",
			args: map[string]any{"operation": "list_tasks", "foo": true},
			want: "不允许额外参数",
		},
		{
			name: "write_allowed_file rejects non-bool overwrite",
			args: map[string]any{
				"operation": "write_allowed_file",
				"filePath":  filepath.Join(workDir, "a.txt"),
				"text":      "hi",
				"overwrite": "yes",
			},
			want: "必须是布尔值",
		},
		{
			name: "calculator_add rejects float operand",
			args: map[string]any{"operation": "calculator_add", "left": 1.5, "right": 2},
			want: "必须是整数",
		},
		{
			name: "calculator_add rejects extra field",
			args: map[string]any{"operation": "calculator_add", "left": 1, "right": 2, "app": "com.apple.calculator"},
			want: "不允许额外参数",
		},
		{
			name: "browser_use open rejects selector",
			args: map[string]any{"operation": "browser_use", "action": "open", "url": "https://example.com", "selector": "@1"},
			want: "不允许额外参数",
		},
		{
			name: "desktop_inspect rejects negative pid",
			args: map[string]any{"operation": "desktop_inspect", "app": "com.apple.TextEdit", "pid": -5},
			want: "必须是正整数",
		},
		{
			name: "desktop_action click rejects text field",
			args: map[string]any{
				"operation": "desktop_action",
				"app":       "com.apple.TextEdit",
				"snapshot":  "snap_0123456789abcdef0123456789abcdef",
				"action":    "click",
				"element":   "elem_1",
				"text":      "unexpected",
			},
			want: "不允许额外参数",
		},
		{
			name: "desktop_action paste_text requires text",
			args: map[string]any{
				"operation": "desktop_action",
				"app":       "com.apple.TextEdit",
				"snapshot":  "snap_0123456789abcdef0123456789abcdef",
				"action":    "paste_text",
				"element":   "elem_1",
			},
			want: "paste_text 需要 text",
		},
		{
			name: "desktop_action wait rejects negative waitMs",
			args: map[string]any{
				"operation": "desktop_action",
				"app":       "com.apple.TextEdit",
				"snapshot":  "snap_0123456789abcdef0123456789abcdef",
				"action":    "wait",
				"waitMs":    -10,
			},
			want: "必须是正整数",
		},
		{
			name: "desktop_open rejects non-bool inspect",
			args: map[string]any{
				"operation": "desktop_open",
				"app":       "com.apple.TextEdit",
				"inspect":   "yes",
			},
			want: "必须是布尔值",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := d.Execute(ctx, tc.args)
			if !res.IsError {
				t.Fatalf("expected validation error, got success: %+v", res)
			}
			if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tc.want) {
				t.Fatalf("expected error containing %q, got: %+v", tc.want, res.Content)
			}
		})
	}
}

func TestToolDefinitionExposesDesktopEnhancements(t *testing.T) {
	d, _ := setupTestEnv(t)
	def := d.ToolDefinition()
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatalf("marshal ToolDefinition failed: %v", err)
	}
	s := string(raw)
	for _, want := range []string{`"paste_text"`, `"wait"`, `"replace"`, `"submit"`, `"waitMs"`, `"inspect"`, `"query"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("ToolDefinition missing %s", want)
		}
	}
}
