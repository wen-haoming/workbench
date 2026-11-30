package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

var (
	tabRegex     = regexp.MustCompile(`^p[1-9]\d*$`)
	uuidRegex    = regexp.MustCompile(`^[a-f0-9-]{36}$`)
	sessionRegex = regexp.MustCompile(`"session"\s*:\s*"([a-f0-9-]+)"`)
)

const browserProgram = `
const existing = (await listTaskSpaces()).find(item => item.name === space);
if (!existing && !create) throw new Error("该浏览器会话已关闭或不存在");
if (existing && existing.ownership !== "agent") {
  console.log(JSON.stringify({
    backend: "ego lite",
    ownership: existing.ownership || "user",
    takenOver: true,
    error: "该浏览器会话已由用户接管，自动化已暂停。请由用户交还控制后重新读取页面。"
  }));
  process.exit(0);
}
const task = await taskSpace(existing ? existing.id : space);
if (task.ownership !== "agent") {
  console.log(JSON.stringify({
    backend: "ego lite",
    ownership: task.ownership || "user",
    takenOver: true,
    error: "该浏览器会话未处于代理控制中，自动化已暂停。"
  }));
  process.exit(0);
}
if (input.action === "close") {
  await task.finish({ keep: [] });
  console.log(JSON.stringify({
    backend: "ego lite",
    ownership: "closed",
    tabs: []
  }));
} else if (input.action === "tabs") {
  const pages = await task.pages();
  const tabs = await Promise.all(pages.map(async p => ({ label: p.label, url: await task.page(p.label).url() })));
  console.log(JSON.stringify({
    backend: "ego lite",
    ownership: task.ownership,
    activeTab: tab,
    tabs
  }));
} else {
  const page = task.page(tab);
  switch (input.action) {
    case "open": await page.goto(input.url, { timeout: 15000 }); break;
    case "click": await page.click(input.selector); break;
    case "fill": await page.fill(input.selector, input.text); break;
    case "press": await page.press(input.selector, input.key); break;
  }
  const updatedPages = await task.pages();
  console.log(JSON.stringify({
    backend: "ego lite",
    ownership: task.ownership,
    activeTab: tab,
    title: await page.title(),
    url: await page.url(),
    tabs: updatedPages.map(p => ({ label: p.label })),
    snapshot: await page.snapshot()
  }));
}
`

type browserInput struct {
	Action   string `json:"action"`
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"`
	Text     string `json:"text,omitempty"`
	Key      string `json:"key,omitempty"`
}

type browserJob struct {
	Session   string       `json:"session"`
	Input     browserInput `json:"input"`
	Tab       string       `json:"tab"`
	Create    bool         `json:"create"`
	ExpiresAt int64        `json:"expiresAt,omitempty"`
}

type browserReply struct {
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type browserPayload struct {
	Backend   string `json:"backend"`
	Session   string `json:"session,omitempty"`
	Ownership string `json:"ownership,omitempty"`
	ActiveTab string `json:"activeTab,omitempty"`
	Title     string `json:"title,omitempty"`
	URL       string `json:"url,omitempty"`
	Tabs      []struct {
		Label string `json:"label"`
		URL   string `json:"url,omitempty"`
	} `json:"tabs,omitempty"`
	Snapshot  string `json:"snapshot,omitempty"`
	TakenOver bool   `json:"takenOver,omitempty"`
	Stopped   bool   `json:"stopped,omitempty"`
	Error     string `json:"error,omitempty"`
}

type browserState struct {
	mu              sync.Mutex
	currentSession  string
	stoppedSessions map[string]bool
	cdpSessions     map[string]*cdpSession
}

func validateBrowserInput(in browserInput) error {
	switch in.Action {
	case "open":
		if in.URL == "" || len(in.URL) > 4096 {
			return errors.New("open 需要有效的 url")
		}
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("网页地址必须使用 HTTP 或 HTTPS")
		}
	case "snapshot", "tabs", "close", "stop":
		// no extra required params
	case "click":
		if in.Selector == "" || len(in.Selector) > 1000 {
			return errors.New("click 需要 selector")
		}
	case "fill":
		if in.Selector == "" || len(in.Selector) > 1000 {
			return errors.New("fill 需要 selector")
		}
		if len(in.Text) > 16000 {
			return errors.New("fill 的 text 过长")
		}
	case "press":
		if in.Selector == "" || len(in.Selector) > 1000 {
			return errors.New("press 需要 selector")
		}
		if in.Key == "" || len(in.Key) > 80 {
			return errors.New("press 需要 key")
		}
	default:
		return fmt.Errorf("不支持的浏览器动作: %s", in.Action)
	}
	return nil
}

func runBrowserDirect(ctx context.Context, executable string, job browserJob) (string, error) {
	if err := validateBrowserInput(job.Input); err != nil {
		return "", err
	}
	if job.Create && job.Input.Action != "open" {
		return "", errors.New("请先用 open 打开网页")
	}
	if _, err := os.Stat(executable); err != nil {
		return "", fmt.Errorf("未找到 ego lite 浏览器助手可执行文件（%s），请先安装或配置 browserExecutable", executable)
	}

	space := "Gemini local bridge " + job.Session
	header, err := json.Marshal(map[string]any{
		"space":  space,
		"input":  job.Input,
		"tab":    job.Tab,
		"create": job.Create,
	})
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf("const {space,input,tab,create} = %s;\n%s", string(header), browserProgram)

	runCtx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, executable, "nodejs")
	cmd.Stdin = strings.NewReader(script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(stderr.String()); s != "" {
			return "", errors.New(truncateRunes(s, 1500))
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("ego lite 调用超时，请查看浏览器当前状态")
		}
		return "", fmt.Errorf("ego lite 调用失败: %w", err)
	}

	out := strings.TrimSpace(stdout.String())
	if out == "" {
		out = strings.TrimSpace(stderr.String())
	}
	return out, nil
}

func submitBrowserJob(ctx context.Context, rootDir string, job browserJob) (string, error) {
	queueDir := filepath.Join(rootDir, "browser-requests")
	heartbeat := filepath.Join(queueDir, "heartbeat")
	info, err := os.Stat(heartbeat)
	if err != nil || time.Since(info.ModTime()) > 8*time.Second {
		return "", errors.New("本机 ego lite 浏览器助手没有运行，请将 browserExecution 设为 direct（按需启动）或启动 worker。")
	}

	id := newUUID()
	reqFile := filepath.Join(queueDir, id+".request")
	tmpFile := filepath.Join(queueDir, id+".tmp")
	respFile := filepath.Join(queueDir, id+".response")
	defer func() {
		_ = os.Remove(reqFile)
		_ = os.Remove(tmpFile)
		_ = os.Remove(respFile)
	}()

	job.ExpiresAt = time.Now().Add(28 * time.Second).UnixMilli()
	payload, err := json.Marshal(job)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(tmpFile, payload, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmpFile, reqFile); err != nil {
		return "", err
	}

	deadline := time.UnixMilli(job.ExpiresAt)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		if raw, err := os.ReadFile(respFile); err == nil {
			var reply browserReply
			if err := json.Unmarshal(raw, &reply); err != nil {
				return "", err
			}
			if !reply.OK {
				return "", errors.New(reply.Error)
			}
			return reply.Output, nil
		}
		time.Sleep(120 * time.Millisecond)
	}
	return "", errors.New("等待本机 ego lite 浏览器超时，请检查页面当前状态。")
}

func formatBrowserResult(session, rawOutput string) (mcp.CallToolResult, bool) {
	var p browserPayload
	if err := json.Unmarshal([]byte(rawOutput), &p); err != nil {
		// UTF-8 safe fallback if output is plain text
		return mcp.TextResult(fmt.Sprintf("[ego lite] session: %s\n%s", session, truncateRunes(rawOutput, 24000))), false
	}
	p.Backend = "ego lite"
	p.Session = session
	if p.Snapshot != "" {
		p.Snapshot = truncateRunes(p.Snapshot, 24000)
	}
	if p.TakenOver || p.Error != "" {
		formatted, _ := json.Marshal(p)
		return mcp.CallToolResult{
			IsError: true,
			Content: []mcp.ContentItem{{Type: "text", Text: "[ego lite] " + string(formatted)}},
		}, true
	}
	formatted, _ := json.Marshal(p)
	return mcp.TextResult("[ego lite]\n" + string(formatted)), false
}

func (d *Dispatcher) browserExec(ctx context.Context, in browserInput, session, tab string, isolated bool) mcp.CallToolResult {
	if tab == "" {
		tab = "p1"
	}
	if !tabRegex.MatchString(tab) {
		return mcp.ErrorResult("tab 必须符合 p1、p2 格式。")
	}
	if session != "" && !uuidRegex.MatchString(session) {
		return mcp.ErrorResult("无效的 session ID。")
	}
	if err := validateBrowserInput(in); err != nil {
		return mcp.ErrorResult(err.Error())
	}
	// Fast path: if a local Chrome/Edge CDP endpoint is active (or session belongs to CDP), use native CDP directly.
	if in.Action != "stop" {
		effSession := session
		if effSession == "" && !isolated {
			d.browser.mu.Lock()
			effSession = d.browser.currentSession
			d.browser.mu.Unlock()
		}
		if res, handled := d.tryBrowserExecCDP(ctx, in, effSession, isolated); handled {
			return res
		}
	}
	if d.cfg.BrowserExecutable == "" {
		return mcp.ErrorResult("未检测到可用的本地 Chrome CDP 调试端口，且 config.json 中未配置 ego lite browserExecutable。")
	}

	d.browser.mu.Lock()
	defer d.browser.mu.Unlock()

	if d.browser.stoppedSessions == nil {
		d.browser.stoppedSessions = map[string]bool{}
	}

	start := time.Now()
	auditArgs := map[string]any{"action": in.Action, "tab": tab, "backend": "ego lite"}

	if err := validateBrowserInput(in); err != nil {
		d.audit.Log("browser_use", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(err.Error())
	}

	existing := session
	if existing == "" && !isolated {
		existing = d.browser.currentSession
	}

	// Handle stop action cleanly: blocks further automation on that session until re-opened or snapshot re-read.
	if in.Action == "stop" {
		if existing == "" {
			return mcp.ErrorResult("没有正在进行的浏览器会话可停止。")
		}
		d.browser.stoppedSessions[existing] = true
		auditArgs["session"] = existing
		d.audit.Log("browser_use", auditArgs, true, start, "")
		out, _ := json.Marshal(browserPayload{
			Backend:   "ego lite",
			Session:   existing,
			Ownership: "paused",
			Stopped:   true,
		})
		return mcp.TextResult("[ego lite]\n" + string(out))
	}

	if existing != "" && d.browser.stoppedSessions[existing] {
		if in.Action != "snapshot" && in.Action != "close" && in.Action != "open" {
			msg := "该 ego lite 浏览器会话已停止。请先调用 browser_observe(action=snapshot) 重新读取页面或 close 关闭会话。"
			d.audit.Log("browser_use", auditArgs, false, start, msg)
			return mcp.ErrorResult(msg)
		}
		// Resume on explicit snapshot or open
		delete(d.browser.stoppedSessions, existing)
	}

	token := existing
	if token == "" {
		token = newUUID()
	}

	job := browserJob{
		Session: token,
		Input:   in,
		Tab:     tab,
		Create:  existing == "",
	}

	var (
		output string
		err    error
	)
	if d.cfg.BrowserExecution == "worker" {
		output, err = submitBrowserJob(ctx, d.cfg.RootDir, job)
	} else {
		output, err = runBrowserDirect(ctx, d.cfg.BrowserExecutable, job)
	}
	if err != nil {
		msg := truncateRunes(err.Error(), 1500)
		d.audit.Log("browser_use", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	if !isolated {
		if in.Action != "close" {
			d.browser.currentSession = token
		} else {
			if d.browser.currentSession == token {
				d.browser.currentSession = ""
			}
			delete(d.browser.stoppedSessions, token)
		}
	}

	auditArgs["session"] = token
	if in.Action == "close" {
		d.audit.Log("browser_use", auditArgs, true, start, "")
		out, _ := json.Marshal(browserPayload{
			Backend:   "ego lite",
			Session:   token,
			Ownership: "closed",
		})
		return mcp.TextResult("[ego lite]\n" + string(out))
	}

	res, isErr := formatBrowserResult(token, output)
	d.audit.Log("browser_use", auditArgs, !isErr, start, "")
	return res
}

func (d *Dispatcher) browserRead(ctx context.Context, rawURL string) mcp.CallToolResult {
	if rawURL == "" {
		return mcp.ErrorResult("请提供要查阅的网页 URL。")
	}
	page := d.browserExec(ctx, browserInput{Action: "open", URL: rawURL}, "", "p1", true)
	if page.IsError {
		return page
	}
	if len(page.Content) == 0 {
		return mcp.ErrorResult("ego lite 浏览器没有返回内容。")
	}
	text := page.Content[0].Text
	match := sessionRegex.FindStringSubmatch(text)
	if len(match) < 2 {
		return mcp.ErrorResult("ego lite 浏览器没有返回会话。")
	}
	closeRes := d.browserExec(ctx, browserInput{Action: "close"}, match[1], "p1", true)
	out := mcp.CallToolResult{
		IsError: closeRes.IsError,
		Content: []mcp.ContentItem{{Type: "text", Text: text}},
	}
	if closeRes.IsError {
		out.Content = append(out.Content, closeRes.Content...)
	}
	return out
}

// RunBrowserWorker runs the optional background file-queue worker for browser operations.
func RunBrowserWorker(ctx context.Context, cfg *config.AppConfig) error {
	if cfg.BrowserExecutable == "" {
		return errors.New("缺少 browserExecutable 配置")
	}
	queueDir := filepath.Join(cfg.RootDir, "browser-requests")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		return err
	}
	heartbeat := filepath.Join(queueDir, "heartbeat")
	writeHeartbeat := func() {
		_ = os.WriteFile(heartbeat, []byte(fmt.Sprintf("%d", os.Getpid())), 0o600)
	}
	writeHeartbeat()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				writeHeartbeat()
			}
		}
	}()

	reqPat := regexp.MustCompile(`^[a-f0-9-]{36}\.request$`)
	respPat := regexp.MustCompile(`^[a-f0-9-]{36}\.response$`)

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		entries, err := os.ReadDir(queueDir)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			for _, name := range names {
				if !reqPat.MatchString(name) && !respPat.MatchString(name) {
					continue
				}
				full := filepath.Join(queueDir, name)
				info, err := os.Lstat(full)
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				if respPat.MatchString(name) {
					if time.Since(info.ModTime()) > 60*time.Second {
						_ = os.Remove(full)
					}
					continue
				}
				if info.Size() > 80000 {
					continue
				}
				workFile := full + ".processing"
				if err := os.Rename(full, workFile); err != nil {
					continue
				}
				id := strings.TrimSuffix(name, ".request")
				replyFile := filepath.Join(queueDir, id+".response")
				replyTmp := workFile + ".result"
				func() {
					defer func() {
						_ = os.Remove(workFile)
						_ = os.Remove(replyTmp)
					}()
					var reply browserReply
					raw, err := os.ReadFile(workFile)
					if err != nil {
						reply = browserReply{OK: false, Error: err.Error()}
					} else {
						var job browserJob
						if err := json.Unmarshal(raw, &job); err != nil {
							reply = browserReply{OK: false, Error: err.Error()}
						} else if job.ExpiresAt > 0 && time.Now().UnixMilli() >= job.ExpiresAt-25000 {
							reply = browserReply{OK: false, Error: "浏览器任务超时，未开始操作。"}
						} else if out, err := runBrowserDirect(ctx, cfg.BrowserExecutable, job); err != nil {
							reply = browserReply{OK: false, Error: err.Error()}
						} else {
							reply = browserReply{OK: true, Output: out}
						}
					}
					if b, err := json.Marshal(reply); err == nil {
						if err := os.WriteFile(replyTmp, b, 0o600); err == nil {
							_ = os.Rename(replyTmp, replyFile)
						}
					}
				}()
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
}
