package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"tether/internal/browser"
	"tether/internal/mcp"
)

type cdpSession struct {
	mu       sync.Mutex // serializes operations on the same CDP tab/session
	TargetID string
	WSURL    string
	BaseURL  string
	Refs     map[string]int
}

func (d *Dispatcher) tryBrowserExecCDP(ctx context.Context, in browserInput, session string, isolated bool) (mcp.CallToolResult, bool) {
	baseURL := browser.DefaultBaseURL()

	// Fast path: only engage CDP if an existing CDP session is active OR local DevTools port is listening.
	d.browser.mu.Lock()
	if d.browser.cdpSessions == nil {
		d.browser.cdpSessions = make(map[string]*cdpSession)
	}
	existing := d.browser.cdpSessions[session]
	d.browser.mu.Unlock()

	if existing == nil && !browser.ProbeCDP(ctx, baseURL) {
		return mcp.CallToolResult{}, false
	}

	start := time.Now()
	auditArgs := map[string]any{"action": in.Action, "backend": "cdp"}

	switch in.Action {
	case "tabs":
		targets, err := browser.ListTargets(ctx, baseURL)
		if err != nil {
			d.audit.Log("browser_use", auditArgs, false, start, err.Error())
			return mcp.ErrorResult(err.Error()), true
		}
		type tabItem struct {
			Label string `json:"label"`
			Title string `json:"title,omitempty"`
			URL   string `json:"url,omitempty"`
		}
		tabs := make([]tabItem, 0, len(targets))
		for i, t := range targets {
			tabs = append(tabs, tabItem{Label: fmt.Sprintf("p%d", i+1), Title: t.Title, URL: t.URL})
		}
		out, _ := json.Marshal(map[string]any{
			"backend":   "cdp",
			"session":   session,
			"ownership": "agent",
			"tabs":      tabs,
		})
		d.audit.Log("browser_use", auditArgs, true, start, "")
		return mcp.TextResult("[cdp]\n" + string(out)), true

	case "close":
		if existing == nil {
			return mcp.ErrorResult("未找到对应的 CDP 浏览器会话。"), true
		}
		_ = browser.CloseTarget(ctx, existing.BaseURL, existing.TargetID)
		d.browser.mu.Lock()
		delete(d.browser.cdpSessions, session)
		if d.browser.currentSession == session {
			d.browser.currentSession = ""
		}
		d.browser.mu.Unlock()
		out, _ := json.Marshal(browserPayload{
			Backend:   "cdp",
			Session:   session,
			Ownership: "closed",
		})
		d.audit.Log("browser_use", auditArgs, true, start, "")
		return mcp.TextResult("[cdp]\n" + string(out)), true
	}

	token := session
	if token == "" {
		token = newUUID()
	}

	sess := existing
	if sess == nil {
		if in.Action != "open" {
			return mcp.ErrorResult("请先用 open 打开网页。"), true
		}
		target, err := browser.CreateTarget(ctx, baseURL, in.URL)
		if err != nil {
			d.audit.Log("browser_use", auditArgs, false, start, err.Error())
			return mcp.ErrorResult(err.Error()), true
		}
		sess = &cdpSession{
			TargetID: target.ID,
			WSURL:    target.WebSocketDebuggerURL,
			BaseURL:  baseURL,
			Refs:     make(map[string]int),
		}
		d.browser.mu.Lock()
		d.browser.cdpSessions[token] = sess
		if !isolated {
			d.browser.currentSession = token
		}
		d.browser.mu.Unlock()
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()

	client, err := browser.DialCDP(ctx, sess.WSURL)
	if err != nil {
		d.audit.Log("browser_use", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("连接 CDP 页面失败: %v", err)), true
	}
	defer client.Close()

	switch in.Action {
	case "open":
		if existing != nil {
			if err := client.Navigate(ctx, in.URL); err != nil {
				d.audit.Log("browser_use", auditArgs, false, start, err.Error())
				return mcp.ErrorResult(err.Error()), true
			}
		} else {
			// Give newly created tab a brief moment to initialize DOM
			select {
			case <-ctx.Done():
				return mcp.ErrorResult(ctx.Err().Error()), true
			case <-time.After(450 * time.Millisecond):
			}
		}
	case "click":
		nodeID, ok := sess.Refs[in.Selector]
		if !ok {
			return mcp.ErrorResult(fmt.Sprintf("未在当前页面快照中找到 %s，请先调用 snapshot。", in.Selector)), true
		}
		if err := client.ClickBackendNode(ctx, nodeID); err != nil {
			d.audit.Log("browser_use", auditArgs, false, start, err.Error())
			return mcp.ErrorResult(err.Error()), true
		}
	case "fill":
		nodeID, ok := sess.Refs[in.Selector]
		if !ok {
			return mcp.ErrorResult(fmt.Sprintf("未在当前页面快照中找到 %s，请先调用 snapshot。", in.Selector)), true
		}
		if err := client.FillBackendNode(ctx, nodeID, in.Text); err != nil {
			d.audit.Log("browser_use", auditArgs, false, start, err.Error())
			return mcp.ErrorResult(err.Error()), true
		}
	case "press":
		nodeID := sess.Refs[in.Selector]
		if err := client.PressKey(ctx, nodeID, in.Key); err != nil {
			d.audit.Log("browser_use", auditArgs, false, start, err.Error())
			return mcp.ErrorResult(err.Error()), true
		}
	case "snapshot":
		// Read below
	}

	snap, err := client.Snapshot(ctx)
	if err != nil {
		d.audit.Log("browser_use", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error()), true
	}

	d.browser.mu.Lock()
	sess.Refs = snap.Refs
	d.browser.mu.Unlock()

	payload := browserPayload{
		Backend:   "cdp",
		Session:   token,
		Ownership: "agent",
		ActiveTab: "p1",
		Title:     snap.Title,
		URL:       snap.URL,
		Snapshot:  truncateRunes(strings.TrimSpace(snap.Snapshot), 24000),
	}
	out, _ := json.Marshal(payload)
	d.audit.Log("browser_use", auditArgs, true, start, "")
	return mcp.TextResult("[cdp]\n" + string(out)), true
}
