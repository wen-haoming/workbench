//go:build darwin

package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/desktop"
)

func newTestREPLDispatcher(t *testing.T, dir string) *Dispatcher {
	t.Helper()
	cfg := &config.AppConfig{
		AllowedDirectories:  []string{dir},
		WritableDirectories: []string{dir},
		MaxReadBytes:        262144,
	}
	logger, err := audit.New(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatalf("audit.New failed: %v", err)
	}
	return NewDispatcher(cfg, logger)
}

func TestREPLPersistentCellsAndReset(t *testing.T) {
	dir := t.TempDir()
	d := newTestREPLDispatcher(t, dir)
	ctx := context.Background()

	// Cell 1: declare persistent state and write explicit output
	res1 := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `var counter = 40; let label = "workbench"; wb.write("init ok"); counter + 2`,
	})
	if res1.IsError {
		t.Fatalf("cell 1 failed: %s", res1.Content[0].Text)
	}
	var p1 map[string]any
	if err := json.Unmarshal([]byte(res1.Content[0].Text), &p1); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if p1["output"] != "init ok" || p1["value"] != "42" {
		t.Fatalf("unexpected cell 1 payload: %#v", p1)
	}

	// Cell 2: reuse variables from Cell 1
	res2 := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `counter += 8; wb.write(label + ":" + counter);`,
	})
	if res2.IsError {
		t.Fatalf("cell 2 failed: %s", res2.Content[0].Text)
	}
	var p2 map[string]any
	_ = json.Unmarshal([]byte(res2.Content[0].Text), &p2)
	if p2["output"] != "workbench:48" {
		t.Fatalf("expected persisted state workbench:48, got %#v", p2)
	}

	// Cell 3: runtime error must NOT destroy the persistent VM
	resErr := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `throw new Error("boom");`,
	})
	if !resErr.IsError || !strings.Contains(resErr.Content[0].Text, "boom") {
		t.Fatalf("expected boom error, got %#v", resErr)
	}
	resAfterErr := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `counter`,
	})
	if resAfterErr.IsError || !strings.Contains(resAfterErr.Content[0].Text, `"value":"48"`) {
		t.Fatalf("VM state lost after error: %#v", resAfterErr)
	}

	// Reset clears state
	resReset := d.Execute(ctx, map[string]any{"operation": "js_reset"})
	if resReset.IsError {
		t.Fatalf("js_reset failed: %s", resReset.Content[0].Text)
	}
	resFresh := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `typeof counter`,
	})
	if resFresh.IsError || !strings.Contains(resFresh.Content[0].Text, `"value":"undefined"`) {
		t.Fatalf("expected undefined after reset, got %#v", resFresh)
	}
}

func TestREPLFileBridgeAndAllowlistSafety(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "demo.txt")
	if err := os.WriteFile(target, []byte("hello world\nsecond line\n"), 0644); err != nil {
		t.Fatal(err)
	}

	d := newTestREPLDispatcher(t, dir)
	ctx := context.Background()

	// Chain read -> patch -> grep -> write in a SINGLE tool call
	code := `
const before = wb.files.read(` + "`" + target + "`" + `);
wb.files.patch(` + "`" + target + "`" + `, "world", "workbench-repl");
const hits = wb.files.grep(` + "`" + dir + "`" + `, "workbench-repl");
wb.write({ beforeLines: before.split("\n").length, matchCount: hits.count });
`
	res := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      code,
	})
	if res.IsError {
		t.Fatalf("chained file script failed: %s", res.Content[0].Text)
	}
	var pFile map[string]any
	_ = json.Unmarshal([]byte(res.Content[0].Text), &pFile)
	if outStr, _ := pFile["output"].(string); !strings.Contains(outStr, `"matchCount": 1`) {
		t.Fatalf("unexpected output: %s", res.Content[0].Text)
	}

	// Verify sandbox has NO Node.js process/require AND allowlist blocks /etc/passwd
	resSec := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code": `
let blocked = false;
try { wb.files.read("/etc/passwd"); } catch (e) { blocked = true; }
wb.write({ hasProcess: typeof process !== "undefined", hasRequire: typeof require !== "undefined", blocked: blocked });
`,
	})
	if resSec.IsError {
		t.Fatalf("security check script failed: %s", resSec.Content[0].Text)
	}
	var pSec map[string]any
	_ = json.Unmarshal([]byte(resSec.Content[0].Text), &pSec)
	out, _ := pSec["output"].(string)
	if !strings.Contains(out, `"hasProcess": false`) || !strings.Contains(out, `"hasRequire": false`) || !strings.Contains(out, `"blocked": true`) {
		t.Fatalf("sandbox/allowlist violation: %s", resSec.Content[0].Text)
	}

	// Verify recursion guard blocks wb.call("js", ...)
	resRec := d.Execute(ctx, map[string]any{
		"operation": "js",
		"code":      `wb.call("js", { code: "1+1" })`,
	})
	if !resRec.IsError || !strings.Contains(resRec.Content[0].Text, "递归") {
		t.Fatalf("expected recursion guard error, got %#v", resRec)
	}
}

func TestComputeInspectDiffAndJSDiffHelper(t *testing.T) {
	before := &desktopSnapshot{
		Title: "Inbox",
		Elements: map[string]desktop.ElementInfo{
			"elem_1": {ID: "elem_1", Role: "AXButton", Name: "Send"},
			"elem_2": {ID: "elem_2", Role: "AXTextField", Name: "Input", Value: "hi"},
			"elem_3": {ID: "elem_3", Role: "AXStaticText", Name: "Draft"},
		},
		RawElements: []desktop.ElementInfo{
			{ID: "elem_1", Role: "AXButton", Name: "Send"},
			{ID: "elem_2", Role: "AXTextField", Name: "Input", Value: "hi"},
			{ID: "elem_3", Role: "AXStaticText", Name: "Draft"},
		},
	}
	after := &desktop.InspectResult{
		Title: "Inbox (Sent)",
		Elements: []desktop.ElementInfo{
			{ID: "elem_1", Role: "AXButton", Name: "Send"},
			{ID: "elem_2", Role: "AXTextField", Name: "Input", Value: ""},
			{ID: "elem_4", Role: "AXStaticText", Name: "Message sent"},
		},
	}

	diff := computeInspectDiff(before, after)
	if diff.TitleChanged == nil || (*diff.TitleChanged)["after"] != "Inbox (Sent)" {
		t.Fatalf("expected title change, got %#v", diff.TitleChanged)
	}
	if len(diff.Added) != 1 || diff.Added[0].ID != "elem_4" {
		t.Fatalf("expected elem_4 added, got %#v", diff.Added)
	}
	if len(diff.Removed) != 1 || diff.Removed[0].ID != "elem_3" {
		t.Fatalf("expected elem_3 removed, got %#v", diff.Removed)
	}
	if len(diff.Changed) != 1 || diff.Changed[0].ID != "elem_2" || diff.Changed[0].BeforeValue != "hi" || diff.Changed[0].AfterValue != "" {
		t.Fatalf("expected elem_2 changed, got %#v", diff.Changed)
	}
	if diff.UnchangedCount != 1 {
		t.Fatalf("expected 1 unchanged, got %d", diff.UnchangedCount)
	}

	// Also verify wb.desktop.diff & wb.findElement inside JS REPL
	d := newTestREPLDispatcher(t, t.TempDir())
	res := d.Execute(context.Background(), map[string]any{
		"operation": "js",
		"code": `
const a = { title: "A", elements: [{ id: "e1", role: "AXButton", name: "Send" }, { id: "e2", role: "AXTextField", name: "Msg", value: "old" }] };
const b = { title: "B", elements: [{ id: "e1", role: "AXButton", name: "Send" }, { id: "e2", role: "AXTextField", name: "Msg", value: "new" }, { id: "e3", role: "AXStaticText", name: "Done" }] };
const d = wb.desktop.diff(a, b);
const btn = wb.findElement(b, "send");
wb.write({ added: d.added.length, changed: d.changed.length, btnId: btn.id });
`,
	})
	if res.IsError {
		t.Fatalf("js diff helper failed: %s", res.Content[0].Text)
	}
	var pDiff map[string]any
	_ = json.Unmarshal([]byte(res.Content[0].Text), &pDiff)
	out, _ := pDiff["output"].(string)
	if !strings.Contains(out, `"added": 1`) || !strings.Contains(out, `"changed": 1`) || !strings.Contains(out, `"btnId": "e1"`) {
		t.Fatalf("unexpected js diff output: %s", res.Content[0].Text)
	}
}

func TestDomainAndSingleToolOperationParity(t *testing.T) {
	d := newTestREPLDispatcher(t, t.TempDir())

	// Collect operations from single-tool schema
	singleProps := d.ToolDefinition().InputSchema["properties"].(map[string]any)
	singleOpsSlice := singleProps["operation"].(map[string]any)["enum"].([]string)
	singleOps := make(map[string]bool, len(singleOpsSlice))
	for _, op := range singleOpsSlice {
		singleOps[op] = true
	}

	// Collect operations from domain-tool specs
	domainOps := make(map[string]bool)
	hasDiffOnly := false
	hasREPLTool := false
	for _, spec := range d.domainSpecs() {
		if spec.Def.Name == "repl" {
			hasREPLTool = true
		}
		if spec.Def.Name == "desktop_act" {
			props := spec.Def.InputSchema["properties"].(map[string]any)
			if _, ok := props["diffOnly"]; ok {
				hasDiffOnly = true
			}
		}
		for _, op := range spec.AllowedOp {
			if domainOps[op] {
				t.Errorf("operation %q registered in multiple domain tools", op)
			}
			domainOps[op] = true
		}
	}

	for op := range singleOps {
		if !domainOps[op] {
			t.Errorf("operation %q present in single tool but missing from domain_tools.go", op)
		}
	}
	for op := range domainOps {
		if !singleOps[op] {
			t.Errorf("operation %q present in domain_tools.go but missing from single tool", op)
		}
	}
	if !hasREPLTool {
		t.Errorf("expected repl tool in domain_tools.go")
	}
	if !hasDiffOnly {
		t.Errorf("expected diffOnly property in desktop_act domain tool schema")
	}
}
