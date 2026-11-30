package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultDevToolsHost = "127.0.0.1"
	defaultDevToolsPort = 9222
)

// DefaultBaseURL returns the default local browser DevTools HTTP base URL.
func DefaultBaseURL() string {
	return fmt.Sprintf("http://%s:%d", defaultDevToolsHost, defaultDevToolsPort)
}

// CDPTarget represents a debuggable browser page target from /json/list.
type CDPTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// PageSnapshot is a compact Accessibility-tree snapshot with @eN references.
type PageSnapshot struct {
	Title    string         `json:"title"`
	URL      string         `json:"url"`
	Snapshot string         `json:"snapshot"`
	Refs     map[string]int `json:"-"` // @eN -> backendDOMNodeId
}

// CDPClient speaks native Chrome DevTools Protocol domains (Page, Accessibility, DOM, Input)
// over a zero-dependency WebSocket without injecting arbitrary page scripts.
type CDPClient struct {
	ws     *wsConn
	nextID atomic.Int64
}

// ProbeCDP checks whether a local browser DevTools endpoint responds within 200ms.
func ProbeCDP(ctx context.Context, baseURL string) bool {
	if baseURL == "" {
		baseURL = DefaultBaseURL()
	}
	probeCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, "GET", strings.TrimRight(baseURL, "/")+"/json/version", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: 200 * time.Millisecond}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// ListTargets fetches open page targets from the DevTools HTTP endpoint.
func ListTargets(ctx context.Context, baseURL string) ([]CDPTarget, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(baseURL, "/")+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	var all []CDPTarget
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	pages := make([]CDPTarget, 0, len(all))
	for _, t := range all {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

// CreateTarget opens a new tab at targetURL via /json/new.
func CreateTarget(ctx context.Context, baseURL, targetURL string) (*CDPTarget, error) {
	if baseURL == "" {
		baseURL = DefaultBaseURL()
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/json/new?" + url.QueryEscape(targetURL)
	client := &http.Client{Timeout: 5 * time.Second}
	var resp *http.Response
	var err error
	for _, method := range []string{"PUT", "GET"} {
		req, rerr := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if rerr != nil {
			return nil, rerr
		}
		resp, err = client.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			break
		}
		if resp != nil {
			resp.Body.Close()
		}
	}
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.StatusCode != http.StatusOK {
		return nil, errors.New("CDP 创建新标签页失败")
	}
	defer resp.Body.Close()
	var t CDPTarget
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return nil, err
	}
	return &t, nil
}

// CloseTarget closes a tab by targetID via /json/close/{id}.
func CloseTarget(ctx context.Context, baseURL, targetID string) error {
	if baseURL == "" {
		baseURL = DefaultBaseURL()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(baseURL, "/")+"/json/close/"+url.PathEscape(targetID), nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// DialCDP connects to a page target WebSocket debugger URL.
func DialCDP(ctx context.Context, wsURL string) (*CDPClient, error) {
	ws, err := dialWS(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	return &CDPClient{ws: ws}, nil
}

// Close closes the underlying WebSocket connection.
func (c *CDPClient) Close() error {
	if c.ws == nil {
		return nil
	}
	return c.ws.Close()
}

// Call sends a single CDP JSON-RPC command and waits for its matching response ID.
func (c *CDPClient) Call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	reqObj := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		reqObj["params"] = params
	}
	raw, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}
	if err := c.ws.WriteText(raw); err != nil {
		return nil, err
	}

	for {
		msg, err := c.ws.ReadText(ctx)
		if err != nil {
			return nil, err
		}
		var env struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
		if env.ID != id {
			continue
		}
		if env.Error != nil {
			return nil, fmt.Errorf("CDP %s 失败 (%d): %s", method, env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	}
}

// Navigate navigates the current tab to targetURL via Page.navigate.
func (c *CDPClient) Navigate(ctx context.Context, targetURL string) error {
	_, _ = c.Call(ctx, "Page.enable", nil)
	if _, err := c.Call(ctx, "Page.navigate", map[string]any{"url": targetURL}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(450 * time.Millisecond):
		return nil
	}
}

type axValue struct {
	Value any `json:"value"`
}

type axNode struct {
	Ignored          bool     `json:"ignored"`
	Role             *axValue `json:"role"`
	Name             *axValue `json:"name"`
	Value            *axValue `json:"value"`
	BackendDOMNodeID int      `json:"backendDOMNodeId"`
}

func axValStr(v *axValue) string {
	if v == nil || v.Value == nil {
		return ""
	}
	switch s := v.Value.(type) {
	case string:
		return strings.TrimSpace(s)
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case bool:
		if s {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func isInteractiveAXRole(role string) bool {
	switch role {
	case "button", "link", "textbox", "searchbox", "combobox", "checkbox", "radio", "menuitem", "tab", "switch", "slider", "spinbutton":
		return true
	default:
		return false
	}
}

// Snapshot reads the native CDP Accessibility tree (Accessibility.getFullAXTree)
// and builds a compact @eN interactive index + visible text summary.
func (c *CDPClient) Snapshot(ctx context.Context) (*PageSnapshot, error) {
	_, _ = c.Call(ctx, "Accessibility.enable", nil)
	resRaw, err := c.Call(ctx, "Accessibility.getFullAXTree", map[string]any{"depth": 12})
	if err != nil {
		return nil, err
	}
	var tree struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := json.Unmarshal(resRaw, &tree); err != nil {
		return nil, err
	}

	refs := make(map[string]int)
	var lines []string
	var texts []string
	title := ""
	idx := 0
	for _, n := range tree.Nodes {
		if n.Ignored {
			continue
		}
		role := axValStr(n.Role)
		name := axValStr(n.Name)
		val := axValStr(n.Value)

		if role == "RootWebArea" && name != "" && title == "" {
			title = name
			continue
		}
		if isInteractiveAXRole(role) && n.BackendDOMNodeID > 0 {
			idx++
			ref := fmt.Sprintf("@e%d", idx)
			refs[ref] = n.BackendDOMNodeID
			label := name
			if val != "" && val != name {
				label = strings.TrimSpace(label + " value=" + val)
			}
			if len([]rune(label)) > 80 {
				label = string([]rune(label)[:80]) + "..."
			}
			lines = append(lines, fmt.Sprintf("%s [%s] %s", ref, role, label))
			if idx >= 180 {
				break
			}
		} else if (role == "StaticText" || role == "heading") && name != "" && len(texts) < 120 {
			texts = append(texts, name)
		}
	}

	var snap strings.Builder
	snap.WriteString(strings.Join(lines, "\n"))
	if len(texts) > 0 {
		if snap.Len() > 0 {
			snap.WriteString("\n---TEXT---\n")
		}
		snap.WriteString(strings.Join(texts, " "))
	}

	pageURL := ""
	if navRaw, err := c.Call(ctx, "Page.getNavigationHistory", nil); err == nil {
		var nav struct {
			CurrentIndex int `json:"currentIndex"`
			Entries      []struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"entries"`
		}
		if json.Unmarshal(navRaw, &nav) == nil && nav.CurrentIndex >= 0 && nav.CurrentIndex < len(nav.Entries) {
			pageURL = nav.Entries[nav.CurrentIndex].URL
			if title == "" {
				title = nav.Entries[nav.CurrentIndex].Title
			}
		}
	}

	return &PageSnapshot{
		Title:    title,
		URL:      pageURL,
		Snapshot: snap.String(),
		Refs:     refs,
	}, nil
}

// ClickBackendNode scrolls a backendDOMNodeId into view and dispatches native CDP mouse events.
func (c *CDPClient) ClickBackendNode(ctx context.Context, backendNodeID int) error {
	_, _ = c.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{"backendNodeId": backendNodeID})
	boxRaw, err := c.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": backendNodeID})
	if err != nil {
		return err
	}
	var box struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if err := json.Unmarshal(boxRaw, &box); err != nil || len(box.Model.Content) < 8 {
		return errors.New("无法获取目标元素的页面坐标")
	}
	q := box.Model.Content
	cx := (q[0] + q[2] + q[4] + q[6]) / 4.0
	cy := (q[1] + q[3] + q[5] + q[7]) / 4.0

	if _, err := c.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": cx, "y": cy, "button": "left", "clickCount": 1,
	}); err != nil {
		return err
	}
	_, err = c.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": cx, "y": cy, "button": "left", "clickCount": 1,
	})
	return err
}

// FillBackendNode focuses a backendDOMNodeId and inserts text via native Input.insertText.
func (c *CDPClient) FillBackendNode(ctx context.Context, backendNodeID int, text string) error {
	if _, err := c.Call(ctx, "DOM.focus", map[string]any{"backendNodeId": backendNodeID}); err != nil {
		if clickErr := c.ClickBackendNode(ctx, backendNodeID); clickErr != nil {
			return err
		}
	}
	_, err := c.Call(ctx, "Input.insertText", map[string]any{"text": text})
	return err
}

// PressKey dispatches native CDP keyDown + keyUp events (optionally focusing backendNodeID first).
func (c *CDPClient) PressKey(ctx context.Context, backendNodeID int, key string) error {
	if backendNodeID > 0 {
		_, _ = c.Call(ctx, "DOM.focus", map[string]any{"backendNodeId": backendNodeID})
	}
	if _, err := c.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": key}); err != nil {
		return err
	}
	_, err := c.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key})
	return err
}
