package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tether/internal/config"
)

func TestReadAllowedFileLineRangeAndLineNumbers(t *testing.T) {
	d, workDir := setupTestEnv(t)
	ctx := context.Background()

	target := filepath.Join(workDir, "lines.txt")
	content := "alpha\nbeta\ngamma\ndelta\nepsilon\n"
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Sliced read returns 1-indexed line numbers and header.
	res := d.Execute(ctx, map[string]any{
		"operation": "read_allowed_file",
		"filePath":  target,
		"startLine": 2,
		"endLine":   4,
	})
	if res.IsError {
		t.Fatalf("unexpected error: %v", res.Content)
	}
	got := res.Content[0].Text
	want := "# lines 2-4 / 5\n2: beta\n3: gamma\n4: delta"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	// Invalid range endLine < startLine should fail.
	res = d.Execute(ctx, map[string]any{
		"operation": "read_allowed_file",
		"filePath":  target,
		"startLine": 4,
		"endLine":   2,
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "不能小于") {
		t.Fatalf("expected invalid range error, got: %+v", res)
	}

	// Large file (> maxReadBytes=4096) can still be read in slices.
	big := filepath.Join(workDir, "big.txt")
	var sb strings.Builder
	for i := 1; i <= 200; i++ {
		sb.WriteString("012345678901234567890123456789\n")
	}
	if err := os.WriteFile(big, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	res = d.Execute(ctx, map[string]any{
		"operation": "read_allowed_file",
		"filePath":  big,
		"startLine": 198,
		"endLine":   200,
	})
	if res.IsError || !strings.Contains(res.Content[0].Text, "# lines 198-200 / 200") {
		t.Fatalf("expected sliced read of big file to succeed, got: %+v", res)
	}
}

func TestPatchFileSingleMultiAndDiagnostics(t *testing.T) {
	d, workDir, logPath := setupTestEnvWithPerms(t, config.PermissionsConfig{})
	ctx := context.Background()

	target := filepath.Join(workDir, "app.go")
	orig := "package main\n\nfunc hello() string {\n\treturn \"foo\"\n}\n\nfunc bye() string {\n\treturn \"foo\"\n}\n"
	if err := os.WriteFile(target, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Ambiguous match without replaceAll should fail with line numbers.
	res := d.Execute(ctx, map[string]any{
		"operation": "patch_file",
		"filePath":  target,
		"oldText":   `return "foo"`,
		"newText":   `return "bar"`,
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "命中 2 处") {
		t.Fatalf("expected ambiguity error, got: %+v", res)
	}

	// 2. Single unique patch succeeds and redacts content in audit log.
	res = d.Execute(ctx, map[string]any{
		"operation": "patch_file",
		"filePath":  target,
		"oldText":   "func hello() string {\n\treturn \"foo\"\n}",
		"newText":   "func hello() string {\n\treturn \"secret-patch-val\"\n}",
	})
	if res.IsError {
		t.Fatalf("expected single patch success, got: %+v", res)
	}
	auditRaw, _ := os.ReadFile(logPath)
	if strings.Contains(string(auditRaw), "secret-patch-val") {
		t.Fatalf("audit log leaked patched content!")
	}

	// 3. Batch edits apply sequentially and atomically.
	res = d.Execute(ctx, map[string]any{
		"operation": "patch_file",
		"filePath":  target,
		"edits": []any{
			map[string]any{"oldText": `"secret-patch-val"`, "newText": `"world"`},
			map[string]any{"oldText": `"foo"`, "newText": `"goodbye"`},
		},
	})
	if res.IsError {
		t.Fatalf("expected batch patch success, got: %+v", res)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if int(payload["replacements"].(float64)) != 2 {
		t.Fatalf("expected 2 replacements, got %+v", payload)
	}
	updated, _ := os.ReadFile(target)
	if !strings.Contains(string(updated), `"world"`) || !strings.Contains(string(updated), `"goodbye"`) {
		t.Fatalf("unexpected file contents after batch patch:\n%s", string(updated))
	}

	// 4. Mismatch returns nearest line hint.
	res = d.Execute(ctx, map[string]any{
		"operation": "patch_file",
		"filePath":  target,
		"oldText":   "func hello() string {\n\treturn \"nonexistent\"\n}",
		"newText":   "x",
	})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "近似行位于第 3 行") {
		t.Fatalf("expected nearest line hint, got: %+v", res)
	}
}

func TestGrepFilesAndFindFiles(t *testing.T) {
	d, workDir := setupTestEnv(t)
	ctx := context.Background()

	sub := filepath.Join(workDir, "pkg")
	skipDir := filepath.Join(workDir, "node_modules")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skipDir, 0o700); err != nil {
		t.Fatal(err)
	}

	_ = os.WriteFile(filepath.Join(sub, "main.go"), []byte("package pkg\n// TODO: optimize token usage\nfunc Run() {}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(sub, "README.md"), []byte("todo: write docs\n"), 0o600)
	_ = os.WriteFile(filepath.Join(sub, "bin.dat"), []byte{0x00, 0x01, 'T', 'O', 'D', 'O'}, 0o600)
	_ = os.WriteFile(filepath.Join(skipDir, "ignored.go"), []byte("// TODO: should be skipped\n"), 0o600)

	// grep_files with caseInsensitive=true & filePattern="*.go"
	res := d.Execute(ctx, map[string]any{
		"operation":       "grep_files",
		"directoryPath":   workDir,
		"query":           "todo",
		"caseInsensitive": true,
		"filePattern":     "*.go",
	})
	if res.IsError {
		t.Fatalf("grep_files failed: %+v", res)
	}
	var grepOut struct {
		Count   int `json:"count"`
		Matches []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Text string `json:"text"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &grepOut); err != nil {
		t.Fatalf("invalid grep json: %v", err)
	}
	if grepOut.Count != 1 || !strings.HasSuffix(grepOut.Matches[0].Path, "main.go") || grepOut.Matches[0].Line != 2 {
		t.Fatalf("unexpected grep result: %+v", grepOut)
	}

	// grep_files with regex
	res = d.Execute(ctx, map[string]any{
		"operation":     "grep_files",
		"directoryPath": workDir,
		"query":         `func\s+Run\(\)`,
		"isRegex":       true,
	})
	if res.IsError || !strings.Contains(res.Content[0].Text, "func Run()") {
		t.Fatalf("expected regex grep match, got: %+v", res)
	}

	// find_files with glob pattern skips node_modules
	res = d.Execute(ctx, map[string]any{
		"operation":     "find_files",
		"directoryPath": workDir,
		"pattern":       "*.go",
	})
	if res.IsError {
		t.Fatalf("find_files failed: %+v", res)
	}
	var findOut struct {
		Count int `json:"count"`
		Files []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &findOut); err != nil {
		t.Fatalf("invalid find json: %v", err)
	}
	if findOut.Count != 1 || !strings.HasSuffix(findOut.Files[0].Path, "main.go") {
		t.Fatalf("unexpected find result: %+v", findOut)
	}
}
