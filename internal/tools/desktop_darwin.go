//go:build darwin

package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"tether/internal/desktop"
	"tether/internal/mcp"
)

const defaultMaxAXElements = 250

type desktopSnapshot struct {
	ID          string
	BundleID    string
	PID         int
	WindowID    uint32
	Title       string
	Bounds      desktop.Bounds
	ScaleFactor float64
	Elements    map[string]desktop.ElementInfo
	RawElements []desktop.ElementInfo
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

type desktopState struct {
	execMu    sync.Mutex // serializes mutating desktop operations under concurrent MCP calls
	mu        sync.Mutex
	stopped   bool
	cancelCur context.CancelFunc
	snapshots map[string]*desktopSnapshot
}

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
	CoordSpace      string   `json:"coordSpace,omitempty"` // "window" (default), "screenshot", or "normalized" (0-1000)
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

func (d *Dispatcher) initDesktopState() {
	if d.desktop.snapshots == nil {
		d.desktop.snapshots = make(map[string]*desktopSnapshot)
	}
}

func resolveAppID(app string) string {
	trimmed := strings.TrimSpace(app)
	if trimmed == "" {
		return ""
	}
	return desktop.ResolveAppBundleID(trimmed)
}

func ensureFrontmost(pid int) bool {
	if desktop.FrontmostPID() == pid {
		return false
	}
	desktop.ActivatePID(pid)
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		if desktop.FrontmostPID() == pid {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return true
}

func hasNonASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

func pasteTextToFocused(pid int, text string, replace, submit bool) error {
	prev, hadPrev := desktop.ClipboardGetText()

	if replace {
		if err := desktop.CGPressKeyForPID(pid, "cmd+a"); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
		if err := desktop.CGPressKeyForPID(pid, "backspace"); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := desktop.ClipboardSetText(text); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)

	if err := desktop.CGPressKeyForPID(pid, "cmd+v"); err != nil {
		if hadPrev {
			_ = desktop.ClipboardSetText(prev)
		}
		return err
	}
	time.Sleep(55 * time.Millisecond)

	if submit {
		if err := desktop.CGPressKeyForPID(pid, "return"); err != nil {
			if hadPrev {
				_ = desktop.ClipboardSetText(prev)
			}
			return err
		}
		time.Sleep(35 * time.Millisecond)
	}

	if hadPrev {
		_ = desktop.ClipboardSetText(prev)
	}
	return nil
}

func filterElementsByQuery(elems []desktop.ElementInfo, query string) []desktop.ElementInfo {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return elems
	}
	matched := make([]desktop.ElementInfo, 0, len(elems))
	for _, el := range elems {
		if strings.Contains(strings.ToLower(el.Name), q) ||
			strings.Contains(strings.ToLower(el.Value), q) ||
			strings.Contains(strings.ToLower(el.Role), q) {
			matched = append(matched, el)
		}
	}
	return matched
}

func (d *Dispatcher) desktopApps() mcp.CallToolResult {
	start := time.Now()
	running, err := desktop.ListRunningApps()
	if err != nil {
		d.audit.Log("desktop_apps", map[string]any{}, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	mode := "allowlist"
	if d.cfg.Permissions.AnyApp {
		mode = "anyApp"
	}

	filtered := []desktop.AppInfo{}
	for _, app := range running {
		if ok, _ := d.cfg.IsAppAllowed(app.BundleID); ok {
			if d.cfg.Permissions.AnyApp && !app.Regular {
				continue
			}
			filtered = append(filtered, app)
		}
	}

	out, _ := json.Marshal(map[string]any{
		"mode":         mode,
		"allowlist":    d.cfg.DesktopApplications,
		"excludedApps": d.cfg.Permissions.ExcludedApps,
		"runningApps":  filtered,
	})
	d.audit.Log("desktop_apps", map[string]any{"mode": mode}, true, start, "")
	return mcp.TextResult(string(out))
}

func (d *Dispatcher) desktopWindows(app string, pidPtr *int) mcp.CallToolResult {
	start := time.Now()
	resolvedApp := resolveAppID(app)
	auditArgs := map[string]any{"app": resolvedApp}
	if resolvedApp != "" {
		if ok, reason := d.cfg.IsAppAllowed(resolvedApp); !ok {
			d.audit.Log("desktop_windows", auditArgs, false, start, reason)
			return mcp.ErrorResult(reason)
		}
	}

	targetPID := 0
	if pidPtr != nil {
		targetPID = *pidPtr
	}
	wins, err := desktop.ListWindows(targetPID)
	if err != nil {
		d.audit.Log("desktop_windows", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	filtered := []desktop.WindowInfo{}
	for _, w := range wins {
		if resolvedApp != "" && w.BundleID != resolvedApp {
			continue
		}
		if w.BundleID != "" {
			if ok, _ := d.cfg.IsAppAllowed(w.BundleID); !ok {
				continue
			}
		} else if !d.cfg.Permissions.AnyApp {
			continue
		}
		filtered = append(filtered, w)
	}

	out, _ := json.Marshal(map[string]any{
		"windows": filtered,
	})
	d.audit.Log("desktop_windows", auditArgs, true, start, "")
	return mcp.TextResult(string(out))
}

func (d *Dispatcher) desktopOpen(ctx context.Context, app string, inspect bool) mcp.CallToolResult {
	d.desktop.execMu.Lock()
	defer d.desktop.execMu.Unlock()

	start := time.Now()
	resolvedApp := resolveAppID(app)
	auditArgs := map[string]any{"app": resolvedApp, "inspect": inspect}
	if ok, reason := d.cfg.IsAppAllowed(resolvedApp); !ok {
		d.audit.Log("desktop_open", auditArgs, false, start, reason)
		return mcp.ErrorResult(reason)
	}

	if err := desktop.OpenBundleID(resolvedApp); err != nil {
		d.audit.Log("desktop_open", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	// Poll briefly until at least one window is ready (returns immediately if already running)
	var matchedPIDs []int
	var wins []desktop.WindowInfo
	for i := 0; i < 10; i++ {
		select {
		case <-ctx.Done():
			return mcp.ErrorResult("打开应用已取消")
		default:
		}
		running, _ := desktop.ListRunningApps()
		matchedPIDs = nil
		for _, a := range running {
			if a.BundleID == resolvedApp {
				matchedPIDs = append(matchedPIDs, a.PID)
			}
		}
		if len(matchedPIDs) > 0 {
			wins, _ = desktop.ListWindows(matchedPIDs[0])
			if len(wins) > 0 {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}

	payload := map[string]any{
		"app":     resolvedApp,
		"pids":    matchedPIDs,
		"windows": wins,
	}

	if inspect && len(matchedPIDs) > 0 && len(wins) > 0 {
		selectedWin := wins[0].WindowID
		for _, w := range wins {
			if w.Focused {
				selectedWin = w.WindowID
				break
			}
		}
		if res, err := desktop.InspectWindow(matchedPIDs[0], selectedWin, defaultMaxAXElements); err == nil {
			res.Windows = wins
			// Auto Vision OCR fallback for sparse AX apps (Qt/WeChat/Canvas/Electron)
			if len(res.Elements) < 5 && res.WindowID > 0 && desktop.ScreenCapturePreflight() {
				if shot, capErr := desktop.CaptureWindowPNG(res.WindowID); capErr == nil && shot != nil {
					if ocrElems, ocrErr := desktop.RecognizeTextInPNG(shot.PNG, res.Bounds); ocrErr == nil && len(ocrElems) > 0 {
						res.Elements = append(res.Elements, ocrElems...)
						payload["ocrFallback"] = true
						payload["ocrElementCount"] = len(ocrElems)
					}
				}
			}
			d.desktop.mu.Lock()
			d.desktop.stopped = false
			d.desktop.mu.Unlock()
			snap := d.storeSnapshot(resolvedApp, res)
			payload["snapshot"] = snap.ID
			payload["pid"] = res.PID
			payload["windowId"] = res.WindowID
			payload["title"] = res.Title
			payload["bounds"] = res.Bounds
			payload["scaleFactor"] = res.ScaleFactor
			payload["elements"] = res.Elements
		} else {
			payload["inspectError"] = err.Error()
		}
	}

	out, _ := json.Marshal(payload)
	d.audit.Log("desktop_open", auditArgs, true, start, "")
	return mcp.TextResult(string(out))
}

func (d *Dispatcher) resolveAppPIDAndWindow(app string, pidPtr *int, winID uint32) (int, uint32, []desktop.WindowInfo, error) {
	running, err := desktop.ListRunningApps()
	if err != nil {
		return 0, 0, nil, err
	}
	var instances []desktop.AppInfo
	for _, a := range running {
		if a.BundleID == app {
			instances = append(instances, a)
		}
	}
	if len(instances) == 0 {
		return 0, 0, nil, fmt.Errorf("应用 %s 未运行，请先调用 desktop_open", app)
	}

	selectedPID := 0
	if pidPtr != nil {
		for _, inst := range instances {
			if inst.PID == *pidPtr {
				selectedPID = inst.PID
				break
			}
		}
		if selectedPID == 0 {
			return 0, 0, nil, fmt.Errorf("未找到 PID=%d 的 %s 进程", *pidPtr, app)
		}
	} else if len(instances) == 1 {
		selectedPID = instances[0].PID
	} else {
		for _, inst := range instances {
			if inst.Active {
				selectedPID = inst.PID
				break
			}
		}
		if selectedPID == 0 {
			return 0, 0, nil, fmt.Errorf("存在多个 %s 进程，请传入目标 pid", app)
		}
	}

	wins, err := desktop.ListWindows(selectedPID)
	if err != nil {
		return 0, 0, nil, err
	}
	selectedWin := winID
	if selectedWin != 0 {
		found := false
		for _, w := range wins {
			if w.WindowID == selectedWin {
				found = true
				break
			}
		}
		if !found {
			return 0, 0, wins, fmt.Errorf("窗口 windowId=%d 已关闭或不属于 PID=%d", selectedWin, selectedPID)
		}
	} else if len(wins) > 0 {
		selectedWin = wins[0].WindowID
		for _, w := range wins {
			if w.Focused {
				selectedWin = w.WindowID
				break
			}
		}
	}
	return selectedPID, selectedWin, wins, nil
}

func (d *Dispatcher) storeSnapshot(bundleID string, res *desktop.InspectResult) *desktopSnapshot {
	d.desktop.mu.Lock()
	defer d.desktop.mu.Unlock()
	d.initDesktopState()

	now := time.Now()
	for k, v := range d.desktop.snapshots {
		if now.After(v.ExpiresAt) {
			delete(d.desktop.snapshots, k)
		}
	}

	elemMap := make(map[string]desktop.ElementInfo, len(res.Elements))
	for _, e := range res.Elements {
		elemMap[e.ID] = e
	}
	id := "snap_" + strings.ReplaceAll(newUUID(), "-", "")
	snap := &desktopSnapshot{
		ID:          id,
		BundleID:    bundleID,
		PID:         res.PID,
		WindowID:    res.WindowID,
		Title:       res.Title,
		Bounds:      res.Bounds,
		ScaleFactor: res.ScaleFactor,
		Elements:    elemMap,
		RawElements: res.Elements,
		CreatedAt:   now,
		ExpiresAt:   now.Add(5 * time.Minute),
	}
	d.desktop.snapshots[id] = snap
	return snap
}

func (d *Dispatcher) desktopInspect(_ context.Context, app string, pidPtr *int, windowID uint32, includeScreenshot, annotateScreenshot, includeOCR bool, query string, imageMaxEdge int) mcp.CallToolResult {
	start := time.Now()
	resolvedApp := resolveAppID(app)
	auditArgs := map[string]any{"app": resolvedApp, "windowId": windowID, "query": query, "includeScreenshot": includeScreenshot, "annotateScreenshot": annotateScreenshot, "includeOCR": includeOCR}

	if ok, reason := d.cfg.IsAppAllowed(resolvedApp); !ok {
		d.audit.Log("desktop_inspect", auditArgs, false, start, reason)
		return mcp.ErrorResult(reason)
	}

	pid, winID, wins, err := d.resolveAppPIDAndWindow(resolvedApp, pidPtr, windowID)
	if err != nil {
		d.audit.Log("desktop_inspect", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	res, err := desktop.InspectWindow(pid, winID, defaultMaxAXElements)
	if err != nil {
		d.audit.Log("desktop_inspect", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	res.Windows = wins

	// Capture screenshot once if requested OR when Vision OCR fallback is needed (sparse AX tree on Canvas/Electron).
	needOCR := includeOCR || len(res.Elements) < 5
	var shot *desktop.ScreenshotResult
	var capErr error
	if (includeScreenshot || needOCR) && res.WindowID > 0 && desktop.ScreenCapturePreflight() {
		shot, capErr = desktop.CaptureWindowPNG(res.WindowID)
	}
	ocrFallbackUsed := false
	ocrCount := 0
	if needOCR && shot != nil {
		if ocrElems, ocrErr := desktop.RecognizeTextInPNG(shot.PNG, res.Bounds); ocrErr == nil && len(ocrElems) > 0 {
			res.Elements = append(res.Elements, ocrElems...)
			ocrFallbackUsed = true
			ocrCount = len(ocrElems)
		}
	}

	// Re-observing clears stopped state so automation can resume safely on fresh state.
	d.desktop.mu.Lock()
	d.desktop.stopped = false
	d.desktop.mu.Unlock()

	snap := d.storeSnapshot(resolvedApp, res)
	visibleElems := filterElementsByQuery(res.Elements, query)

	payload := map[string]any{
		"snapshot":    snap.ID,
		"app":         resolvedApp,
		"pid":         res.PID,
		"windowId":    res.WindowID,
		"title":       res.Title,
		"bounds":      res.Bounds,
		"scaleFactor": res.ScaleFactor,
		"windows":     wins,
		"elements":    visibleElems,
	}
	if ocrFallbackUsed {
		payload["ocrFallback"] = true
		payload["ocrElementCount"] = ocrCount
	}
	if strings.TrimSpace(query) != "" {
		payload["query"] = query
		payload["totalElements"] = len(res.Elements)
	}

	var items []mcp.ContentItem
	if includeScreenshot && res.WindowID > 0 {
		if shot == nil && capErr == nil {
			shot, capErr = desktop.CaptureWindowPNG(res.WindowID)
		}
		if capErr != nil {
			payload["screenshotError"] = capErr.Error()
		} else if shot != nil {
			pngData := shot.PNG
			if annotateScreenshot {
				if marked, annErr := desktop.AnnotateScreenshotPNG(shot.PNG, visibleElems, shot.ScaleFactor); annErr == nil {
					pngData = marked
				}
			}
			comp := compressScreenshotForMCP(pngData, shot.ScaleFactor, imageMaxEdge)
			payload["screenshot"] = map[string]any{
				"pixelWidth":          comp.PixelWidth,
				"pixelHeight":         comp.PixelHeight,
				"originalPixelWidth":  comp.OriginalPixelWidth,
				"originalPixelHeight": comp.OriginalPixelHeight,
				"scaleFactor":         comp.ScaleFactor,
				"mimeType":            comp.MimeType,
				"annotated":           annotateScreenshot,
			}
			items = append(items, mcp.ContentItem{
				Type:     "image",
				MimeType: comp.MimeType,
				Data:     base64.StdEncoding.EncodeToString(comp.Data),
			})
		}
	}

	raw, _ := json.Marshal(payload)
	allItems := append([]mcp.ContentItem{{Type: "text", Text: string(raw)}}, items...)
	d.audit.Log("desktop_inspect", auditArgs, true, start, "")
	return mcp.CallToolResult{Content: allItems}
}

func (d *Dispatcher) desktopStop() mcp.CallToolResult {
	start := time.Now()
	d.desktop.mu.Lock()
	d.desktop.stopped = true
	if d.desktop.cancelCur != nil {
		d.desktop.cancelCur()
	}
	d.desktop.mu.Unlock()
	desktop.HideControlHUD()

	d.audit.Log("desktop_stop", map[string]any{}, true, start, "")
	out, _ := json.Marshal(map[string]any{
		"stopped": true,
		"message": "已停止桌面操作队列并阻断后续输入；恢复前请重新调用 desktop_inspect。",
	})
	return mcp.TextResult(string(out))
}



func (d *Dispatcher) desktopActionBatch(ctx context.Context, req desktopActionRequest) mcp.CallToolResult {
	d.desktop.execMu.Lock()
	defer d.desktop.execMu.Unlock()

	start := time.Now()
	resolvedApp := resolveAppID(req.App)
	auditArgs := map[string]any{"app": resolvedApp, "snapshot": req.Snapshot, "stepCount": len(req.Steps)}

	if ok, reason := d.cfg.IsAppAllowed(resolvedApp); !ok {
		d.audit.Log("desktop_action", auditArgs, false, start, reason)
		return mcp.ErrorResult(reason)
	}

	d.desktop.mu.Lock()
	if d.desktop.stopped {
		d.desktop.mu.Unlock()
		msg := "桌面操作已停止，已阻断后续输入。请先调用 desktop_inspect 重新观察窗口。"
		d.audit.Log("desktop_action", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	d.initDesktopState()
	snap, exists := d.desktop.snapshots[req.Snapshot]
	if !exists || snap.BundleID != resolvedApp || time.Now().After(snap.ExpiresAt) {
		d.desktop.mu.Unlock()
		msg := "快照不存在或已过期，请重新调用 desktop_inspect。"
		d.audit.Log("desktop_action", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	batchCtx, cancel := context.WithCancel(ctx)
	d.desktop.cancelCur = cancel
	d.desktop.mu.Unlock()
	defer func() {
		cancel()
		d.desktop.mu.Lock()
		d.desktop.cancelCur = nil
		d.desktop.mu.Unlock()
	}()

	// Verify window & PID still exist before executing
	if alive, curPID := desktop.WindowExists(snap.WindowID); !alive || curPID != snap.PID {
		d.desktop.mu.Lock()
		delete(d.desktop.snapshots, req.Snapshot)
		d.desktop.mu.Unlock()
		msg := "目标窗口已关闭或应用已重启，旧引用已失效，请重新 desktop_inspect。"
		d.audit.Log("desktop_action", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	frontInitial := desktop.FrontmostPID()
	foregroundActivated := false
	executedSteps := 0

	// Capture pre-action screenshot for visual diffing when IncludeScreenshot is enabled.
	var beforeShot *desktop.ScreenshotResult
	if req.IncludeScreenshot && snap.WindowID > 0 && desktop.ScreenCapturePreflight() {
		beforeShot, _ = desktop.CaptureWindowPNG(snap.WindowID)
	}

	// Pre-check risky targets before executing any step unless confirmRisky=true.
	if !req.ConfirmRisky {
		for i, s := range req.Steps {
			var label string
			switch s.Action {
			case "click":
				if s.Element != "" {
					if el, ok := snap.Elements[s.Element]; ok {
						label = el.Name + " " + el.Value
					}
				}
			case "click_by_name":
				label = s.Name
			case "menu":
				label = strings.Join(s.MenuPath, " > ")
			}
			if risky, kw := checkRiskyDesktopTarget(label); risky {
				msg := fmt.Sprintf("第 %d 步触发宿主机高危操作拦截（命中关键词 %q，目标 %q）。请向用户确认后，传入 confirmRisky=true 再执行。", i+1, kw, strings.TrimSpace(label))
				d.audit.Log("desktop_action", auditArgs, false, start, msg)
				return mcp.ErrorResult(msg)
			}
		}
	}

	// Show floating non-activating AI-control HUD indicator (excluded from screenshots).
	desktop.ShowControlHUD(fmt.Sprintf("Workbench · AI 操控中 (%s) · 按 Esc 急停", resolvedApp))
	defer desktop.HideControlHUD()

	// Track user's cursor baseline for takeover detection; every coordinate click/scroll
	// restores the user's cursor immediately (<25ms) so it never stays hijacked across steps.
	lastRestoredX, lastRestoredY, hasLastRestored := desktop.CGGetCursorPos()

	clickWithInstantRestore := func(x, y float64) error {
		origX, origY, hasOrig := desktop.CGGetCursorPos()
		desktop.FlashControlPoint(x, y)
		err := desktop.CGClick(x, y)
		if hasOrig {
			desktop.CGWarpCursor(origX, origY)
			lastRestoredX, lastRestoredY, hasLastRestored = origX, origY, true
		}
		return err
	}

	doubleClickWithInstantRestore := func(x, y float64) error {
		origX, origY, hasOrig := desktop.CGGetCursorPos()
		desktop.FlashControlPoint(x, y)
		err := desktop.CGDoubleClick(x, y)
		if hasOrig {
			desktop.CGWarpCursor(origX, origY)
			lastRestoredX, lastRestoredY, hasLastRestored = origX, origY, true
		}
		return err
	}

	rightClickWithInstantRestore := func(x, y float64) error {
		origX, origY, hasOrig := desktop.CGGetCursorPos()
		desktop.FlashControlPoint(x, y)
		err := desktop.CGRightClick(x, y)
		if hasOrig {
			desktop.CGWarpCursor(origX, origY)
			lastRestoredX, lastRestoredY, hasLastRestored = origX, origY, true
		}
		return err
	}

	dragWithInstantRestore := func(fromX, fromY, toX, toY float64) error {
		origX, origY, hasOrig := desktop.CGGetCursorPos()
		desktop.FlashControlPoint(fromX, fromY)
		err := desktop.CGDrag(fromX, fromY, toX, toY)
		if hasOrig {
			desktop.CGWarpCursor(origX, origY)
			lastRestoredX, lastRestoredY, hasLastRestored = origX, origY, true
		}
		return err
	}

	scrollWithInstantRestore := func(x, y float64, dir string) error {
		origX, origY, hasOrig := desktop.CGGetCursorPos()
		err := desktop.CGScroll(x, y, dir)
		if hasOrig {
			desktop.CGWarpCursor(origX, origY)
			lastRestoredX, lastRestoredY, hasLastRestored = origX, origY, true
		}
		return err
	}

	resolveTargetScreenPoint := func(elemID string, xPtr, yPtr *float64, coordSpace string) (float64, float64, error) {
		if elemID != "" {
			elem, ok := snap.Elements[elemID]
			if !ok {
				return 0, 0, fmt.Errorf("当前快照中未找到控件 %s", elemID)
			}
			if elem.Bounds == nil {
				return 0, 0, fmt.Errorf("控件 %s 缺少坐标信息", elemID)
			}
			return elem.Bounds.X + elem.Bounds.Width/2, elem.Bounds.Y + elem.Bounds.Height/2, nil
		}
		if xPtr != nil && yPtr != nil {
			lx, ly, err := resolveWindowPoint(*xPtr, *yPtr, coordSpace, snap.Bounds, snap.ScaleFactor)
			if err != nil {
				return 0, 0, err
			}
			return snap.Bounds.X + lx, snap.Bounds.Y + ly, nil
		}
		return 0, 0, fmt.Errorf("需要 element 或 x, y 坐标")
	}

	// Pre-activate window once upfront if any step needs foreground keyboard/mouse input
	needsForeground := false
	for _, s := range req.Steps {
		if s.Action == "paste_text" || s.Action == "type" || s.Action == "press" ||
			s.Action == "double_click" || s.Action == "right_click" || s.Action == "hover" || s.Action == "drag" ||
			(s.Action == "click" && (s.Element == "" || s.ForceCoordinate)) {
			needsForeground = true
			break
		}
	}
	if needsForeground {
		if ensureFrontmost(snap.PID) {
			foregroundActivated = true
		}
	}

	focusElementForInput := func(elemID string) error {
		elem, ok := snap.Elements[elemID]
		if !ok {
			return fmt.Errorf("当前快照中未找到控件 %s", elemID)
		}
		if ensureFrontmost(snap.PID) {
			foregroundActivated = true
		}
		// Prefer native AXFocus first (zero cursor movement!) for standard macOS text controls.
		isNativeInput := elem.Role == "AXTextField" || elem.Role == "AXTextArea" ||
			elem.Role == "AXSearchField" || elem.Role == "AXComboBox"
		if isNativeInput && len(elem.Path) > 0 {
			if err := desktop.AXFocus(snap.PID, snap.WindowID, elem.Path); err == nil {
				time.Sleep(25 * time.Millisecond)
				return nil
			}
		}
		// Fallback for Electron/Web contenteditable: instant-restore coordinate click
		if elem.Bounds != nil && elem.Bounds.Width > 2 && elem.Bounds.Height > 2 {
			cx := elem.Bounds.X + elem.Bounds.Width/2
			cy := elem.Bounds.Y + elem.Bounds.Height/2
			if err := clickWithInstantRestore(cx, cy); err == nil {
				time.Sleep(30 * time.Millisecond)
				return nil
			}
		}
		if err := desktop.AXFocus(snap.PID, snap.WindowID, elem.Path); err != nil {
			return err
		}
		time.Sleep(25 * time.Millisecond)
		return nil
	}

	stepsStart := time.Now()
	mutatedInBatch := false
	for i, step := range req.Steps {
		desktop.ShowControlHUD(fmt.Sprintf("Workbench · AI 操控中 (%d/%d %s) · 按 Esc 急停", i+1, len(req.Steps), step.Action))
		select {
		case <-batchCtx.Done():
			msg := fmt.Sprintf("操作已取消（已执行 %d/%d 步）", executedSteps, len(req.Steps))
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		default:
		}
		if desktop.IsEscapeKeyPressed() {
			d.desktop.mu.Lock()
			d.desktop.stopped = true
			d.desktop.mu.Unlock()
			msg := fmt.Sprintf("检测到物理 Esc 急停按键（已执行 %d/%d 步），已立即熔断并阻断后续输入。", executedSteps, len(req.Steps))
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		if i > 0 && hasLastRestored {
			if curX, curY, ok := desktop.CGGetCursorPos(); ok && isUserCursorTakeover(lastRestoredX, lastRestoredY, curX, curY) {
				d.desktop.mu.Lock()
				d.desktop.stopped = true
				d.desktop.mu.Unlock()
				msg := fmt.Sprintf("检测到用户主动大幅移动鼠标接管控制权（已执行 %d/%d 步），已立即急停。", executedSteps, len(req.Steps))
				d.audit.Log("desktop_action", auditArgs, false, start, msg)
				return mcp.ErrorResult(msg)
			}
		}
		d.desktop.mu.Lock()
		stoppedNow := d.desktop.stopped
		d.desktop.mu.Unlock()
		if stoppedNow {
			msg := fmt.Sprintf("收到停止指令（已执行 %d/%d 步），已阻断后续输入", executedSteps, len(req.Steps))
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		if alive, curPID := desktop.WindowExists(snap.WindowID); !alive || curPID != snap.PID {
			msg := fmt.Sprintf("第 %d 步前检测到窗口已关闭或进程变化，已停止批量执行", i+1)
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		if i > 0 && foregroundActivated && desktop.FrontmostPID() != snap.PID {
			msg := fmt.Sprintf("第 %d 步前检测到焦点被用户接管（当前前台 PID=%d），已暂停执行，请重新 desktop_inspect", i+1, desktop.FrontmostPID())
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}

		var stepErr error
		switch step.Action {
		case "click":
			if step.Element != "" {
				elem, ok := snap.Elements[step.Element]
				if !ok {
					stepErr = fmt.Errorf("当前快照中未找到控件 %s", step.Element)
					break
				}
				if !step.ForceCoordinate && (slices.Contains(elem.Actions, "AXPress") || slices.Contains(elem.Actions, "AXConfirm") || len(elem.Actions) == 0) {
					stepErr = desktop.AXPress(snap.PID, snap.WindowID, elem.Path)
					if stepErr == nil {
						break
					}
				}
				if elem.Bounds == nil {
					if stepErr == nil {
						stepErr = fmt.Errorf("控件 %s 不支持 AXPress 且缺少坐标信息", step.Element)
					}
					break
				}
				cx := elem.Bounds.X + elem.Bounds.Width/2
				cy := elem.Bounds.Y + elem.Bounds.Height/2
				if desktop.IsPointOccluded(snap.WindowID, cx, cy) {
					if ensureFrontmost(snap.PID) {
						foregroundActivated = true
					}
					if desktop.IsPointOccluded(snap.WindowID, cx, cy) {
						stepErr = fmt.Errorf("控件 %s 坐标 (%.0f, %.0f) 被其他窗口遮挡", step.Element, cx, cy)
						break
					}
				}
				stepErr = clickWithInstantRestore(cx, cy)
			} else if step.X != nil && step.Y != nil {
				lx, ly, err := resolveWindowPoint(*step.X, *step.Y, step.CoordSpace, snap.Bounds, snap.ScaleFactor)
				if err != nil {
					stepErr = err
					break
				}
				sx := snap.Bounds.X + lx
				sy := snap.Bounds.Y + ly
				if desktop.IsPointOccluded(snap.WindowID, sx, sy) {
					if ensureFrontmost(snap.PID) {
						foregroundActivated = true
					}
					if desktop.IsPointOccluded(snap.WindowID, sx, sy) {
						stepErr = fmt.Errorf("目标坐标 (%.0f, %.0f) 被其他窗口遮挡", sx, sy)
						break
					}
				}
				stepErr = clickWithInstantRestore(sx, sy)
			} else {
				stepErr = fmt.Errorf("click 需要 element 或 x, y 坐标")
			}

		case "double_click", "right_click":
			sx, sy, err := resolveTargetScreenPoint(step.Element, step.X, step.Y, step.CoordSpace)
			if err != nil {
				stepErr = err
				break
			}
			if desktop.IsPointOccluded(snap.WindowID, sx, sy) {
				if ensureFrontmost(snap.PID) {
					foregroundActivated = true
				}
				if desktop.IsPointOccluded(snap.WindowID, sx, sy) {
					stepErr = fmt.Errorf("目标坐标 (%.0f, %.0f) 被其他窗口遮挡", sx, sy)
					break
				}
			}
			if step.Action == "double_click" {
				stepErr = doubleClickWithInstantRestore(sx, sy)
			} else {
				stepErr = rightClickWithInstantRestore(sx, sy)
			}

		case "hover":
			sx, sy, err := resolveTargetScreenPoint(step.Element, step.X, step.Y, step.CoordSpace)
			if err != nil {
				stepErr = err
				break
			}
			if ensureFrontmost(snap.PID) {
				foregroundActivated = true
			}
			desktop.FlashControlPoint(sx, sy)
			stepErr = desktop.CGHover(sx, sy)
			if stepErr == nil {
				lastRestoredX, lastRestoredY, hasLastRestored = sx, sy, true
			}

		case "drag":
			fromX, fromY, err := resolveTargetScreenPoint(step.Element, step.X, step.Y, step.CoordSpace)
			if err != nil {
				stepErr = err
				break
			}
			if step.ToX == nil || step.ToY == nil {
				stepErr = fmt.Errorf("drag 需要 toX 和 toY 目标坐标")
				break
			}
			toLX, toLY, err := resolveWindowPoint(*step.ToX, *step.ToY, step.CoordSpace, snap.Bounds, snap.ScaleFactor)
			if err != nil {
				stepErr = err
				break
			}
			toX := snap.Bounds.X + toLX
			toY := snap.Bounds.Y + toLY
			if ensureFrontmost(snap.PID) {
				foregroundActivated = true
			}
			stepErr = dragWithInstantRestore(fromX, fromY, toX, toY)

		case "set_value":
			elem, ok := snap.Elements[step.Element]
			if !ok {
				stepErr = fmt.Errorf("当前快照中未找到控件 %s", step.Element)
				break
			}
			if step.Text == nil {
				stepErr = fmt.Errorf("set_value 需要 text")
				break
			}
			stepErr = desktop.AXSetValue(snap.PID, snap.WindowID, elem.Path, *step.Text)

		case "paste_text":
			if step.Text == nil {
				stepErr = fmt.Errorf("paste_text 需要 text")
				break
			}
			if ensureFrontmost(snap.PID) {
				foregroundActivated = true
			}
			if step.Element != "" {
				if err := focusElementForInput(step.Element); err != nil {
					stepErr = err
					break
				}
			}
			stepErr = pasteTextToFocused(snap.PID, *step.Text, step.Replace, step.Submit)

		case "type":
			if step.Text == nil {
				stepErr = fmt.Errorf("type 需要 text")
				break
			}
			if ensureFrontmost(snap.PID) {
				foregroundActivated = true
			}
			if step.Element != "" {
				if err := focusElementForInput(step.Element); err != nil {
					stepErr = err
					break
				}
			}
			// Auto-route non-ASCII (e.g. Chinese) or replace/submit through reliable clipboard paste
			if hasNonASCII(*step.Text) || step.Replace || step.Submit {
				stepErr = pasteTextToFocused(snap.PID, *step.Text, step.Replace, step.Submit)
			} else {
				stepErr = desktop.CGTypeUnicode(*step.Text)
			}

		case "press":
			if ensureFrontmost(snap.PID) {
				foregroundActivated = true
			}
			stepErr = desktop.CGPressKeyForPID(snap.PID, step.Key)

		case "menu":
			if len(step.MenuPath) == 0 {
				stepErr = fmt.Errorf("menu 需要 menuPath")
				break
			}
			stepErr = desktop.AXClickMenu(snap.PID, step.MenuPath)

		case "scroll":
			cx := snap.Bounds.X + snap.Bounds.Width/2
			cy := snap.Bounds.Y + snap.Bounds.Height/2
			if step.Element != "" {
				if elem, ok := snap.Elements[step.Element]; ok && elem.Bounds != nil {
					cx = elem.Bounds.X + elem.Bounds.Width/2
					cy = elem.Bounds.Y + elem.Bounds.Height/2
				}
			}
			stepErr = scrollWithInstantRestore(cx, cy, step.Direction)

		case "click_by_name":
			targetName := strings.ToLower(strings.TrimSpace(step.Name))
			if targetName == "" {
				stepErr = fmt.Errorf("click_by_name 需要 name")
				break
			}
			var matched *desktop.ElementInfo
			findInList := func(list []desktop.ElementInfo) *desktop.ElementInfo {
				for idx := range list {
					if strings.EqualFold(strings.TrimSpace(list[idx].Name), targetName) {
						return &list[idx]
					}
				}
				for idx := range list {
					if strings.Contains(strings.ToLower(list[idx].Name), targetName) ||
						strings.Contains(strings.ToLower(list[idx].Value), targetName) {
						return &list[idx]
					}
				}
				return nil
			}
			// If an earlier step in this batch mutated the UI, refresh AX first so paths never go stale.
			if mutatedInBatch {
				if fresh, err := desktop.InspectWindow(snap.PID, snap.WindowID, defaultMaxAXElements); err == nil {
					matched = findInList(fresh.Elements)
				}
			}
			if matched == nil {
				matched = findInList(snap.RawElements)
			}
			if matched == nil && !mutatedInBatch {
				if fresh, err := desktop.InspectWindow(snap.PID, snap.WindowID, defaultMaxAXElements); err == nil {
					matched = findInList(fresh.Elements)
				}
			}
			if matched == nil {
				stepErr = fmt.Errorf("未找到名称包含 %q 的控件", step.Name)
				break
			}
			if !step.ForceCoordinate && len(matched.Path) > 0 {
				stepErr = desktop.AXPress(snap.PID, snap.WindowID, matched.Path)
				if stepErr == nil {
					break
				}
			}
			if matched.Bounds == nil {
				break
			}
			cx := matched.Bounds.X + matched.Bounds.Width/2
			cy := matched.Bounds.Y + matched.Bounds.Height/2
			stepErr = clickWithInstantRestore(cx, cy)

		case "wait_until_stable":
			timeout := step.TimeoutMs
			if timeout <= 0 {
				timeout = 6000
			}
			if timeout > 20000 {
				timeout = 20000
			}
			deadline := time.Now().Add(time.Duration(timeout) * time.Millisecond)
			prevSig := ""
			stableCount := 0
			for time.Now().Before(deadline) {
				select {
				case <-batchCtx.Done():
					stepErr = batchCtx.Err()
				case <-time.After(250 * time.Millisecond):
				}
				if stepErr != nil {
					break
				}
				curView, err := desktop.InspectWindow(snap.PID, snap.WindowID, defaultMaxAXElements)
				if err != nil {
					continue
				}
				var sb strings.Builder
				sb.WriteString(curView.Title)
				sb.WriteByte('|')
				sb.WriteString(strconv.Itoa(len(curView.Elements)))
				for _, el := range curView.Elements {
					sb.WriteByte('|')
					sb.WriteString(el.Name)
					sb.WriteByte('=')
					sb.WriteString(el.Value)
				}
				sig := sb.String()
				if sig == prevSig {
					stableCount++
					if stableCount >= 2 {
						break
					}
				} else {
					prevSig = sig
					stableCount = 0
				}
			}

		case "wait":
			ms := step.WaitMs
			if ms <= 0 {
				ms = 300
			}
			if ms > 5000 {
				ms = 5000
			}
			select {
			case <-batchCtx.Done():
				stepErr = batchCtx.Err()
			case <-time.After(time.Duration(ms) * time.Millisecond):
			}

		default:
			stepErr = fmt.Errorf("不支持的桌面动作: %s", step.Action)
		}

		if stepErr != nil {
			msg := fmt.Sprintf("第 %d 步 (%s) 失败: %v", i+1, step.Action, stepErr)
			d.audit.Log("desktop_action", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		executedSteps++
		if step.Action != "wait" && step.Action != "wait_until_stable" {
			mutatedInBatch = true
		}
		if i < len(req.Steps)-1 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	stepsMs := time.Since(stepsStart).Milliseconds()

	// Wait briefly and read back updated AX state
	time.Sleep(35 * time.Millisecond)
	postStart := time.Now()
	afterRes, readErr := desktop.InspectWindow(snap.PID, snap.WindowID, defaultMaxAXElements)
	postInspectMs := time.Since(postStart).Milliseconds()
	var newSnapID string
	var status, summary string
	if readErr != nil {
		status = "unconfirmed"
		summary = fmt.Sprintf("动作已执行，但回读失败: %v", readErr)
	} else {
		newSnap := d.storeSnapshot(resolvedApp, afterRes)
		newSnapID = newSnap.ID
		status, summary = diffInspect(snap, afterRes)
	}

	payload := map[string]any{
		"app":                 resolvedApp,
		"pid":                 snap.PID,
		"windowId":            snap.WindowID,
		"executedSteps":       executedSteps,
		"verificationStatus":  status,
		"verificationSummary": summary,
		"foregroundActivated": foregroundActivated && frontInitial != snap.PID,
		"timingMs": map[string]any{
			"steps":       stepsMs,
			"postInspect": postInspectMs,
			"total":       time.Since(start).Milliseconds(),
		},
	}
	if newSnapID != "" {
		payload["snapshot"] = newSnapID
		payload["title"] = afterRes.Title
		if req.DiffOnly {
			payload["diff"] = computeInspectDiff(snap, afterRes)
			payload["totalElements"] = len(afterRes.Elements)
		} else {
			payload["elements"] = afterRes.Elements
		}
	}

	var items []mcp.ContentItem
	if req.IncludeScreenshot && snap.WindowID > 0 {
		if shot, err := desktop.CaptureWindowPNG(snap.WindowID); err == nil {
			if status == "event_sent" && beforeShot != nil && pngVisualChanged(beforeShot.PNG, shot.PNG) {
				payload["verificationStatus"] = "observed_visual_change"
				payload["verificationSummary"] = "未检测到控件树变化，但检测到窗口画面像素已更新（Canvas/自绘界面）"
			}
			pngData := shot.PNG
			if req.AnnotateScreenshot && afterRes != nil {
				if marked, annErr := desktop.AnnotateScreenshotPNG(shot.PNG, afterRes.Elements, shot.ScaleFactor); annErr == nil {
					pngData = marked
				}
			}
			comp := compressScreenshotForMCP(pngData, shot.ScaleFactor, req.ImageMaxEdge)
			payload["screenshot"] = map[string]any{
				"pixelWidth":          comp.PixelWidth,
				"pixelHeight":         comp.PixelHeight,
				"originalPixelWidth":  comp.OriginalPixelWidth,
				"originalPixelHeight": comp.OriginalPixelHeight,
				"scaleFactor":         comp.ScaleFactor,
				"mimeType":            comp.MimeType,
				"annotated":           req.AnnotateScreenshot,
			}
			items = append(items, mcp.ContentItem{
				Type:     "image",
				MimeType: comp.MimeType,
				Data:     base64.StdEncoding.EncodeToString(comp.Data),
			})
		}
	}

	raw, _ := json.Marshal(payload)
	allItems := append([]mcp.ContentItem{{Type: "text", Text: string(raw)}}, items...)
	d.audit.Log("desktop_action", auditArgs, true, start, "")
	return mcp.CallToolResult{Content: allItems}
}

// calculatorAdd drives native macOS Calculator via Go cgo Accessibility and reads back the display value.
func (d *Dispatcher) calculatorAdd(ctx context.Context, left, right int) mcp.CallToolResult {
	d.desktop.execMu.Lock()
	defer d.desktop.execMu.Unlock()

	start := time.Now()
	auditArgs := map[string]any{"left": left, "right": right}
	if left < 0 || left > 999 || right < 0 || right > 999 {
		msg := "操作数必须是 0–999 之间的整数。"
		d.audit.Log("calculator_add", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	if !desktop.AXIsTrusted() {
		msg := "未授予 macOS 辅助功能权限（AXIsProcessTrusted=false），请在系统设置 -> 隐私与安全性 -> 辅助功能中授权。"
		d.audit.Log("calculator_add", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	const calcBundle = "com.apple.calculator"
	if err := desktop.OpenBundleID(calcBundle); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	var pid int
	var winID uint32
	for i := 0; i < 15; i++ {
		select {
		case <-ctx.Done():
			return mcp.ErrorResult("计算器操作已取消")
		default:
		}
		p, w, _, err := d.resolveAppPIDAndWindow(calcBundle, nil, 0)
		if err == nil && w > 0 {
			pid, winID = p, w
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if pid == 0 || winID == 0 {
		msg := "未能找到 macOS 原生计算器窗口。"
		d.audit.Log("calculator_add", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	pressButton := func(names ...string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		view, err := desktop.InspectWindow(pid, winID, defaultMaxAXElements)
		if err != nil {
			return err
		}
		for _, want := range names {
			for _, el := range view.Elements {
				if el.Role == "AXButton" && strings.EqualFold(strings.TrimSpace(el.Name), want) {
					return desktop.AXPress(pid, winID, el.Path)
				}
			}
		}
		return fmt.Errorf("未找到计算器按钮: %v", names)
	}

	if err := pressButton("All Clear", "Clear", "全部清除", "清除", "AC", "C"); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	time.Sleep(40 * time.Millisecond)

	pressDigits := func(n int) error {
		for _, ch := range strconv.Itoa(n) {
			dStr := string(ch)
			if err := pressButton(dStr); err != nil {
				return err
			}
			time.Sleep(30 * time.Millisecond)
		}
		return nil
	}

	if err := pressDigits(left); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	if err := pressButton("Add", "+", "加", "Plus"); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	time.Sleep(30 * time.Millisecond)
	if err := pressDigits(right); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	if err := pressButton("Equals", "=", "等于", "Equal"); err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}
	time.Sleep(100 * time.Millisecond)

	after, err := desktop.InspectWindow(pid, winID, defaultMaxAXElements)
	if err != nil {
		d.audit.Log("calculator_add", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	displayVal := ""
	for _, el := range after.Elements {
		if el.Role == "AXStaticText" || el.Role == "AXTextField" {
			val := strings.TrimSpace(el.Value)
			if val == "" {
				val = strings.TrimSpace(el.Name)
			}
			val = strings.Map(func(r rune) rune {
				if unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) || r == ',' || r == '，' {
					return -1
				}
				return r
			}, val)
			if val == strconv.Itoa(left+right) {
				displayVal = val
				break
			}
		}
	}
	if displayVal == "" {
		msg := "未能核对计算器显示值。"
		d.audit.Log("calculator_add", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	auditArgs["calculatorPID"] = pid
	auditArgs["display"] = displayVal
	d.audit.Log("calculator_add", auditArgs, true, start, "")
	out, _ := json.Marshal(map[string]any{
		"left":          left,
		"right":         right,
		"display":       displayVal,
		"calculatorPID": pid,
		"source":        "macOS Calculator accessibility display (Go native)",
	})
	return mcp.TextResult(string(out))
}
