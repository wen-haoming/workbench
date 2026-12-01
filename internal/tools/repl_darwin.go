//go:build darwin

package tools

/*
#cgo LDFLAGS: -framework JavaScriptCore
#include "repl_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime/cgo"
	"strings"
	"sync"
	"time"
	"unsafe"

	"tether/internal/mcp"
)

const (
	defaultREPLTimeoutMs = 30000
	maxREPLTimeoutMs     = 120000
	maxREPLOutputBytes   = 131072 // 128 KiB per cell
	maxREPLCallsPerCell  = 64
)

type replState struct {
	mu          sync.Mutex
	jsc         C.wb_jsc_ctx_t
	handle      cgo.Handle
	cellCount   int
	cellCtx     context.Context
	outputs     []string
	outputBytes int
	callsInCell int
	images      []mcp.ContentItem
}

type replCallbackTarget struct {
	d *Dispatcher
}

const replBootstrapJS = `
(function() {
  function parseMaybeJSON(raw) {
    if (typeof raw !== "string") return raw;
    try { return JSON.parse(raw); } catch (_) { return raw; }
  }

  function call(op, args) {
    const payload = args ? JSON.stringify(args) : "{}";
    return parseMaybeJSON(__wbNative.call(String(op), payload));
  }

  function write(val) {
    if (val === undefined) return;
    const text = (typeof val === "string") ? val : JSON.stringify(val, null, 2);
    __wbNative.write(text);
  }

  function sleep(ms) {
    __wbNative.sleep(Number(ms) || 100);
  }

  function findElements(snap, query) {
    const elems = (snap && Array.isArray(snap.elements)) ? snap.elements : (Array.isArray(snap) ? snap : []);
    const q = String(query || "").trim().toLowerCase();
    if (!q) return elems;
    return elems.filter(function(el) {
      return (el.name && el.name.toLowerCase().includes(q)) ||
             (el.value && el.value.toLowerCase().includes(q)) ||
             (el.role && el.role.toLowerCase().includes(q));
    });
  }

  function findElement(snap, query) {
    const elems = (snap && Array.isArray(snap.elements)) ? snap.elements : (Array.isArray(snap) ? snap : []);
    const q = String(query || "").trim().toLowerCase();
    if (!q) return elems[0] || null;
    for (let i = 0; i < elems.length; i++) {
      if (elems[i].name && elems[i].name.trim().toLowerCase() === q) return elems[i];
    }
    const matches = findElements(elems, q);
    return matches.length > 0 ? matches[0] : null;
  }

  function diffSnapshots(before, after) {
    const bElems = (before && Array.isArray(before.elements)) ? before.elements : [];
    const aElems = (after && Array.isArray(after.elements)) ? after.elements : [];
    const sig = function(el) {
      return [el.role || "", el.name || "", el.value || ""].join("|");
    };
    const bMap = new Map();
    for (const el of bElems) bMap.set(el.id, el);
    const aMap = new Map();
    for (const el of aElems) aMap.set(el.id, el);

    const added = [];
    const removed = [];
    const changed = [];
    for (const el of aElems) {
      const prev = bMap.get(el.id);
      if (!prev) {
        added.push(el);
      } else if (sig(prev) !== sig(el)) {
        changed.push({ id: el.id, role: el.role, before: { name: prev.name, value: prev.value }, after: { name: el.name, value: el.value } });
      }
    }
    for (const el of bElems) {
      if (!aMap.has(el.id)) removed.push({ id: el.id, role: el.role, name: el.name, value: el.value });
    }
    return {
      titleChanged: before && after && before.title !== after.title ? { before: before.title, after: after.title } : null,
      added: added,
      removed: removed,
      changed: changed,
      unchangedCount: aElems.length - added.length - changed.length
    };
  }

  const wb = {
    call: call,
    write: write,
    sleep: sleep,
    findElement: findElement,
    findElements: findElements,
    desktop: {
      apps: function() { return call("desktop_apps", {}); },
      windows: function(app, pid) {
        const a = {};
        if (app) a.app = app;
        if (pid) a.pid = pid;
        return call("desktop_windows", a);
      },
      open: function(app, inspect) {
        const a = { app: app };
        if (inspect !== undefined) a.inspect = Boolean(inspect);
        return call("desktop_open", a);
      },
      inspect: function(app, opts) {
        return call("desktop_inspect", Object.assign({ app: app }, opts || {}));
      },
      action: function(app, snapshot, actionOrSteps, opts) {
        const snapId = (snapshot && typeof snapshot === "object") ? snapshot.snapshot : snapshot;
        const base = Object.assign({ app: app, snapshot: snapId }, opts || {});
        if (Array.isArray(actionOrSteps)) {
          base.actions = actionOrSteps;
        } else if (actionOrSteps && typeof actionOrSteps === "object") {
          Object.assign(base, actionOrSteps);
        }
        return call("desktop_action", base);
      },
      stop: function() { return call("desktop_stop", {}); },
      diff: diffSnapshots
    },
    browser: {
      read: function(url) { return call("browser_read", { url: url }); },
      open: function(url, opts) { return call("browser_use", Object.assign({ action: "open", url: url }, opts || {})); },
      click: function(session, selector, tab) {
        const a = { action: "click", session: session, selector: selector };
        if (tab) a.tab = tab;
        return call("browser_use", a);
      },
      fill: function(session, selector, text, tab) {
        const a = { action: "fill", session: session, selector: selector, text: text };
        if (tab) a.tab = tab;
        return call("browser_use", a);
      },
      press: function(session, selector, key, tab) {
        const a = { action: "press", session: session, selector: selector, key: key };
        if (tab) a.tab = tab;
        return call("browser_use", a);
      },
      snapshot: function(session, tab) {
        const a = { action: "snapshot", session: session };
        if (tab) a.tab = tab;
        return call("browser_observe", a);
      },
      tabs: function(session) { return call("browser_observe", { action: "tabs", session: session }); },
      close: function(session) { return call("browser_use", { action: "close", session: session }); }
    },
    files: {
      list: function(dir) { return call("list_allowed_files", { directoryPath: dir }); },
      find: function(dir, opts) { return call("find_files", Object.assign({ directoryPath: dir }, opts || {})); },
      grep: function(dir, query, opts) { return call("grep_files", Object.assign({ directoryPath: dir, query: query }, opts || {})); },
      read: function(filePath, opts) { return call("read_allowed_file", Object.assign({ filePath: filePath }, opts || {})); },
      patch: function(filePath, oldText, newText, opts) {
        return call("patch_file", Object.assign({ filePath: filePath, oldText: oldText, newText: newText }, opts || {}));
      },
      write: function(filePath, text, overwrite) {
        return call("write_allowed_file", { filePath: filePath, text: text, overwrite: Boolean(overwrite) });
      }
    },
    http: {
      get: function(url, headers) {
        const a = { url: url, method: "GET" };
        if (headers) a.headers = headers;
        return call("http_request", a);
      },
      request: function(url, opts) { return call("http_request", Object.assign({ url: url }, opts || {})); }
    },
    tasks: {
      list: function() { return call("list_tasks", {}); },
      run: function(taskName) { return call("run_task", { taskName: taskName }); },
      exec: function(command, opts) { return call("run_command", Object.assign({ command: command }, opts || {})); }
    },
    help: function() {
      return [
        "wb.call(op, args) | wb.write(val) | wb.sleep(ms) | wb.findElement(snap, query) | wb.findElements(snap, query)",
        "wb.desktop: apps(), windows(app,pid), open(app,inspect), inspect(app,opts), action(app,snap,actionOrSteps,opts), stop(), diff(snapA,snapB)",
        "wb.browser: read(url), open(url,opts), click(s,sel,tab), fill(s,sel,text,tab), press(s,sel,key,tab), snapshot(s,tab), tabs(s), close(s)",
        "wb.files: list(dir), find(dir,opts), grep(dir,query,opts), read(path,opts), patch(path,old,new,opts), write(path,text,overwrite)",
        "wb.http: get(url,headers), request(url,opts)",
        "wb.tasks: list(), run(name), exec(cmd,opts)"
      ].join("\n");
    }
  };

  Object.defineProperty(globalThis, "wb", { value: wb, writable: false, configurable: false, enumerable: true });
  globalThis.console = {
    log: function() {
      const parts = [];
      for (let i = 0; i < arguments.length; i++) {
        const v = arguments[i];
        parts.push(typeof v === "string" ? v : JSON.stringify(v));
      }
      write(parts.join(" "));
    }
  };
})();
`

func (d *Dispatcher) ensureREPLLocked() error {
	if d.repl.jsc != nil {
		return nil
	}
	h := cgo.NewHandle(&replCallbackTarget{d: d})
	ctx := C.wb_jsc_create(C.uintptr_t(h))
	if ctx == nil {
		h.Delete()
		return fmt.Errorf("无法初始化 macOS JavaScriptCore 运行时")
	}
	cBoot := C.CString(replBootstrapJS)
	defer C.free(unsafe.Pointer(cBoot))
	var outRes, outErr *C.char
	ok := C.wb_jsc_eval(ctx, cBoot, &outRes, &outErr)
	if outRes != nil {
		C.free(unsafe.Pointer(outRes))
	}
	if !ok {
		errText := "bootstrap failed"
		if outErr != nil {
			errText = C.GoString(outErr)
			C.free(unsafe.Pointer(outErr))
		}
		C.wb_jsc_release(ctx)
		h.Delete()
		return fmt.Errorf("REPL 初始化失败: %s", errText)
	}
	if outErr != nil {
		C.free(unsafe.Pointer(outErr))
	}
	d.repl.jsc = ctx
	d.repl.handle = h
	d.repl.cellCount = 0
	return nil
}

//export wb_go_repl_call
func wb_go_repl_call(handle C.uintptr_t, cOp *C.char, cArgsJSON *C.char, outErr **C.char) *C.char {
	target, ok := cgo.Handle(handle).Value().(*replCallbackTarget)
	if !ok || target == nil || target.d == nil {
		*outErr = C.CString("REPL 句柄无效")
		return nil
	}
	d := target.d
	op := strings.TrimSpace(C.GoString(cOp))
	if op == "" {
		*outErr = C.CString("operation 不能为空")
		return nil
	}
	if op == "js" || op == "js_reset" {
		*outErr = C.CString("禁止在 js REPL 内部递归调用 js 或 js_reset")
		return nil
	}
	if d.repl.cellCtx != nil && d.repl.cellCtx.Err() != nil {
		*outErr = C.CString("当前 js Cell 执行超时或已取消")
		return nil
	}
	d.repl.callsInCell++
	if d.repl.callsInCell > maxREPLCallsPerCell {
		*outErr = C.CString(fmt.Sprintf("单次 js Cell 调用 wb.call 次数超过上限 (%d)", maxREPLCallsPerCell))
		return nil
	}

	args := map[string]any{}
	rawArgs := strings.TrimSpace(C.GoString(cArgsJSON))
	if rawArgs != "" && rawArgs != "null" && rawArgs != "undefined" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			*outErr = C.CString(fmt.Sprintf("wb.call(%s) 参数 JSON 无效: %v", op, err))
			return nil
		}
	}
	args["operation"] = op

	execCtx := d.repl.cellCtx
	if execCtx == nil {
		execCtx = context.Background()
	}
	res := d.Execute(execCtx, args)

	var textParts []string
	for _, item := range res.Content {
		switch item.Type {
		case "text":
			textParts = append(textParts, item.Text)
		case "image":
			d.repl.images = append(d.repl.images, item)
		}
	}
	joined := strings.Join(textParts, "\n")
	if res.IsError {
		if joined == "" {
			joined = fmt.Sprintf("操作 %s 执行失败", op)
		}
		*outErr = C.CString(joined)
		return nil
	}
	return C.CString(joined)
}

//export wb_go_repl_write
func wb_go_repl_write(handle C.uintptr_t, cText *C.char) *C.char {
	target, ok := cgo.Handle(handle).Value().(*replCallbackTarget)
	if !ok || target == nil || target.d == nil {
		return C.CString("REPL 句柄无效")
	}
	d := target.d
	text := C.GoString(cText)
	if d.repl.outputBytes+len(text) > maxREPLOutputBytes {
		return C.CString(fmt.Sprintf("wb.write 输出超过单次上限 (%d bytes)", maxREPLOutputBytes))
	}
	d.repl.outputs = append(d.repl.outputs, text)
	d.repl.outputBytes += len(text)
	return nil
}

//export wb_go_repl_sleep
func wb_go_repl_sleep(handle C.uintptr_t, cMs C.int) *C.char {
	target, ok := cgo.Handle(handle).Value().(*replCallbackTarget)
	if !ok || target == nil || target.d == nil {
		return C.CString("REPL 句柄无效")
	}
	d := target.d
	ms := int(cMs)
	if ms < 1 {
		ms = 1
	}
	if ms > 15000 {
		ms = 15000
	}
	ctx := d.repl.cellCtx
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return C.CString("wb.sleep 被超时或取消中断")
	case <-time.After(time.Duration(ms) * time.Millisecond):
		return nil
	}
}

func (d *Dispatcher) evalJS(ctx context.Context, code string, timeoutMs int) mcp.CallToolResult {
	d.repl.mu.Lock()
	defer d.repl.mu.Unlock()

	start := time.Now()
	if timeoutMs <= 0 {
		timeoutMs = defaultREPLTimeoutMs
	}
	if timeoutMs > maxREPLTimeoutMs {
		timeoutMs = maxREPLTimeoutMs
	}
	auditArgs := map[string]any{
		"codeLen":   len(code),
		"timeoutMs": timeoutMs,
	}

	if err := d.ensureREPLLocked(); err != nil {
		d.audit.Log("js", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	cellCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	d.repl.cellCtx = cellCtx
	d.repl.outputs = nil
	d.repl.outputBytes = 0
	d.repl.callsInCell = 0
	d.repl.images = nil
	defer func() {
		d.repl.cellCtx = nil
		d.repl.outputs = nil
		d.repl.images = nil
	}()

	cCode := C.CString(code)
	defer C.free(unsafe.Pointer(cCode))

	var outRes, outErr *C.char
	ok := C.wb_jsc_eval(d.repl.jsc, cCode, &outRes, &outErr)
	var resultText, errText string
	if outRes != nil {
		resultText = C.GoString(outRes)
		C.free(unsafe.Pointer(outRes))
	}
	if outErr != nil {
		errText = C.GoString(outErr)
		C.free(unsafe.Pointer(outErr))
	}

	d.repl.cellCount++
	auditArgs["cell"] = d.repl.cellCount
	auditArgs["calls"] = d.repl.callsInCell

	if !ok {
		d.audit.Log("js", auditArgs, false, start, errText)
		payload := map[string]any{
			"ok":         false,
			"cell":       d.repl.cellCount,
			"error":      errText,
			"calls":      d.repl.callsInCell,
			"durationMs": time.Since(start).Milliseconds(),
		}
		if len(d.repl.outputs) > 0 {
			payload["output"] = strings.Join(d.repl.outputs, "\n")
		}
		raw, _ := json.Marshal(payload)
		return mcp.ErrorResult(string(raw))
	}

	payload := map[string]any{
		"ok":         true,
		"cell":       d.repl.cellCount,
		"calls":      d.repl.callsInCell,
		"durationMs": time.Since(start).Milliseconds(),
	}
	if len(d.repl.outputs) > 0 {
		payload["output"] = strings.Join(d.repl.outputs, "\n")
	}
	if resultText != "" {
		payload["value"] = resultText
	}
	raw, _ := json.Marshal(payload)
	items := append([]mcp.ContentItem{{Type: "text", Text: string(raw)}}, d.repl.images...)
	d.audit.Log("js", auditArgs, true, start, "")
	return mcp.CallToolResult{Content: items}
}

func (d *Dispatcher) resetJS() mcp.CallToolResult {
	d.repl.mu.Lock()
	defer d.repl.mu.Unlock()

	start := time.Now()
	if d.repl.jsc != nil {
		C.wb_jsc_release(d.repl.jsc)
		d.repl.jsc = nil
	}
	if d.repl.handle != 0 {
		d.repl.handle.Delete()
		d.repl.handle = 0
	}
	prevCells := d.repl.cellCount
	d.repl.cellCount = 0

	d.audit.Log("js_reset", map[string]any{"clearedCells": prevCells}, true, start, "")
	raw, _ := json.Marshal(map[string]any{
		"ok":           true,
		"clearedCells": prevCells,
		"message":      "已重置持久化 JS REPL 会话，所有变量与状态已清空。",
	})
	return mcp.TextResult(string(raw))
}
