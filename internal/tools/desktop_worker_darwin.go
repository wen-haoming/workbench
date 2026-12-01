//go:build darwin

package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/desktop"
	"tether/internal/mcp"
)

// RunDesktopWorker serves desktop operations over a low-latency Unix Domain Socket
// (desktop.sock) with a backward-compatible file-queue fallback in the user's graphical session.
func RunDesktopWorker(ctx context.Context, cfg *config.AppConfig) error {
	dir := desktopQueue(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("桌面助手通信目录必须仅对当前用户可读写")
	}
	lock, err := root.OpenFile("worker.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ErrDesktopWorkerAlreadyRunning
	}

	log, err := audit.New(cfg.LogFile)
	if err != nil {
		return err
	}
	workerConfig := *cfg
	workerConfig.DesktopExecution = "direct"
	d := NewDispatcher(&workerConfig, log)

	// Start low-latency Unix Domain Socket listener (0o600)
	sockPath := desktopSocketPath(cfg)
	_ = os.Remove(sockPath)
	ln, sockErr := net.Listen("unix", sockPath)
	transport := "file_queue"
	if sockErr == nil {
		_ = os.Chmod(sockPath, 0o600)
		transport = "uds"
		defer func() {
			_ = ln.Close()
			_ = os.Remove(sockPath)
		}()
	}

	heartbeat := func() error {
		return writeDesktopJSON(dir, desktopHeartbeatName, desktopHeartbeat{
			Updated:       time.Now(),
			Accessibility: desktop.AXIsTrusted(),
			ScreenCapture: desktop.ScreenCapturePreflight(),
			Transport:     transport,
		})
	}
	if err := heartbeat(); err != nil {
		return err
	}
	defer root.Remove(desktopHeartbeatName)

	// Shared executor for both UDS and file-queue jobs.
	// Read-only queries (desktop_apps, desktop_windows) and desktop_stop bypass the mutation lock
	// so a slow GUI app can never stall health checks or app/window listing.
	var execMu sync.Mutex
	var activeCancel context.CancelFunc
	opSem := make(chan struct{}, 1)

	var cfgMu sync.RWMutex
	triggerEmergencyStop := func() {
		execMu.Lock()
		if activeCancel != nil {
			activeCancel()
		}
		execMu.Unlock()
		stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_ = d.Execute(stopCtx, map[string]any{"operation": "desktop_stop"})
		desktop.HideControlHUD()
	}

	// Wire native macOS Control Center UI callbacks
	runtimeDir := config.DefaultRuntimeDir()
	binPath := filepath.Join(runtimeDir, "workbench")
	if _, err := os.Stat(binPath); err != nil {
		if self, err2 := os.Executable(); err2 == nil {
			binPath = self
		}
	}
	desktop.RegisterUIProvider(desktop.UIStateProvider{
		GetStateJSON: func() string {
			cfgMu.RLock()
			anyApp := workerConfig.Permissions.AnyApp
			cfgMu.RUnlock()

			cdpOK := false
			if conn, err := net.DialTimeout("tcp", "127.0.0.1:9222", 120*time.Millisecond); err == nil {
				cdpOK = true
				_ = conn.Close()
			}

			geminiCopy := fmt.Sprintf("命令: %s\n参数: --config %s", binPath, cfg.ConfigPath)
			mcpObj := map[string]any{
				"mcpServers": map[string]any{
					"workbench": map[string]any{
						"command": binPath,
						"args":    []string{"--config", cfg.ConfigPath},
					},
				},
			}
			mcpBytes, _ := json.MarshalIndent(mcpObj, "", "  ")

			payload := map[string]any{
				"version":        "0.5.0",
				"transport":      transport,
				"accessibility":  desktop.AXIsTrusted(),
				"screenCapture":  desktop.ScreenCapturePreflight(),
				"chromeCDP":      cdpOK,
				"anyApp":         anyApp,
				"hudEnabled":     desktop.IsHUDEnabled(),
				"binaryPath":     binPath,
				"configPath":     cfg.ConfigPath,
				"runtimeDir":     runtimeDir,
				"skillsDir":      SkillsDir(cfg),
				"logFile":        cfg.LogFile,
				"geminiMcpCopy":  geminiCopy,
				"mcpJsonSnippet": string(mcpBytes),
				"auditLines":     readRecentAuditLines(cfg.LogFile, 20),
				"auditEntries":   readRecentAuditEntries(cfg.LogFile, 50),
			}
			b, _ := json.Marshal(payload)
			return string(b)
		},
		ToggleAnyApp: func(enabled bool) {
			cfgMu.Lock()
			workerConfig.Permissions.AnyApp = enabled
			cfgMu.Unlock()
			_ = config.UpdateAnyApp(cfg.ConfigPath, enabled)
		},
		ToggleHUD: func(enabled bool) {
			desktop.SetHUDEnabled(enabled)
		},
		EmergencyStop: triggerEmergencyStop,
		ListSkillsJSON: func() string {
			items, err := ListLocalSkills(cfg, true)
			if err != nil {
				return "[]"
			}
			b, _ := json.Marshal(items)
			return string(b)
		},
		ReadSkillJSON: func(name string) string {
			content, info, err := ReadLocalSkill(cfg, name)
			if err != nil {
				return "{}"
			}
			b, _ := json.Marshal(map[string]any{
				"name":        info.Name,
				"description": info.Description,
				"enabled":     info.Enabled,
				"builtIn":     info.BuiltIn,
				"sourceUrl":   info.SourceURL,
				"sha256":      info.SHA256,
				"updatedAt":   info.UpdatedAt,
				"content":     content,
			})
			return string(b)
		},
		ToggleSkill: func(name string, enabled bool) bool {
			return ToggleLocalSkill(cfg, name, enabled) == nil
		},
		PreviewRemoteSkillJSON: func(rawURL string) string {
			prev := PreviewRemoteSkill(ctx, rawURL)
			b, _ := json.Marshal(prev)
			return string(b)
		},
		InstallSkillJSON: func(name, sourceURL, content string) string {
			info, err := InstallLocalSkill(cfg, name, content, sourceURL, true)
			if err != nil {
				b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
				return string(b)
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "skill": info})
			return string(b)
		},
		DeleteSkill: func(name string) bool {
			return DeleteLocalSkill(cfg, name) == nil
		},
	})

	executeJob := func(job desktopJob) mcp.CallToolResult {
		op, _ := job.Args["operation"].(string)
		if op == desktopShowUIOp {
			desktop.ShowControlCenter()
			return mcp.TextResult("ok")
		}
		if !isDesktopOperation(op) {
			return mcp.ErrorResult("Workbench 仅接受桌面操作")
		}
		remaining := time.Until(job.Deadline)
		if remaining <= 0 || remaining > desktopRequestTimeout {
			remaining = desktopRequestTimeout
		}
		jobCtx, cancel := context.WithTimeout(ctx, remaining)
		defer cancel()

		if op == "desktop_stop" {
			execMu.Lock()
			if activeCancel != nil {
				activeCancel()
			}
			execMu.Unlock()
			return d.Execute(jobCtx, job.Args)
		}
		if op == "desktop_apps" || op == "desktop_windows" {
			return d.Execute(jobCtx, job.Args)
		}

		select {
		case opSem <- struct{}{}:
			defer func() { <-opSem }()
		case <-jobCtx.Done():
			return mcp.ErrorResult("桌面助手正在执行上一条操作，等待超时；请先调用 desktop_stop 或稍后重试。")
		}

		execMu.Lock()
		activeCancel = cancel
		execMu.Unlock()
		defer func() {
			execMu.Lock()
			activeCancel = nil
			execMu.Unlock()
		}()

		return d.Execute(jobCtx, job.Args)
	}

	// Serve Unix Domain Socket connections concurrently (serialized inside executeJob except desktop_stop).
	if ln != nil {
		go func() {
			<-ctx.Done()
			_ = ln.Close()
		}()
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
					var job desktopJob
					if err := json.NewDecoder(io.LimitReader(c, desktopMaxRequest)).Decode(&job); err != nil {
						return
					}
					_ = c.SetDeadline(time.Now().Add(desktopRequestTimeout))
					res := executeJob(job)
					_ = json.NewEncoder(c).Encode(res)
				}(conn)
			}
		}()
	}

	poll := time.NewTicker(desktopQueuePoll)
	defer poll.Stop()
	health := time.NewTicker(2 * time.Second)
	defer health.Stop()

	for {
		select {
		case <-ctx.Done():
			desktop.HideControlHUD()
			return nil
		case <-health.C:
			if err := heartbeat(); err != nil {
				return err
			}
		case <-poll.C:
			// Check fallback show_ui trigger file
			if _, err := root.Lstat(desktopShowUITrigger); err == nil {
				_ = root.Remove(desktopShowUITrigger)
				desktop.ShowControlCenter()
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				name := entry.Name()
				if !entry.Type().IsRegular() || !desktopJobName.MatchString(name) {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					continue
				}
				if time.Since(info.ModTime()) > 2*desktopRequestTimeout {
					_ = root.Remove(name)
					continue
				}
				if filepath.Ext(name) != ".request" {
					continue
				}
				var job desktopJob
				if err := readDesktopJSON(root, name, desktopMaxRequest, &job); err != nil {
					_ = root.Remove(name)
					continue
				}
				replyName := name[:len(name)-len(".request")] + ".response"
				if err := root.Remove(name); err != nil {
					continue
				}
				go func(j desktopJob, reply string) {
					if ctx.Err() == nil {
						_ = writeDesktopJSON(dir, reply, executeJob(j))
					}
				}(job, replyName)
			}
		}
	}
}

func readRecentAuditLines(logFile string, maxLines int) []string {
	if logFile == "" || maxLines <= 0 {
		return nil
	}
	f, err := os.Open(logFile)
	if err != nil {
		return nil
	}
	defer f.Close()

	// Read at most the last 64KB to keep UI refresh sub-millisecond
	if st, err := f.Stat(); err == nil && st.Size() > 65536 {
		_, _ = f.Seek(-65536, io.SeekEnd)
	}
	var rawLines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			rawLines = append(rawLines, line)
		}
	}
	if len(rawLines) > maxLines {
		rawLines = rawLines[len(rawLines)-maxLines:]
	}

	out := make([]string, 0, len(rawLines))
	for i := len(rawLines) - 1; i >= 0; i-- {
		var rec map[string]any
		if err := json.Unmarshal([]byte(rawLines[i]), &rec); err != nil {
			continue
		}
		ts, _ := rec["timestamp"].(string)
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = t.Local().Format("15:04:05")
		} else if len(ts) >= 19 {
			ts = ts[11:19]
		}
		op, _ := rec["operation"].(string)
		if op == "" {
			op, _ = rec["tool"].(string)
		}
		target := ""
		if args, ok := rec["args"].(map[string]any); ok {
			if app, ok := args["app"].(string); ok && app != "" {
				target = app
			} else if url, ok := args["url"].(string); ok && url != "" {
				target = url
			}
		}
		status := "OK"
		if okVal, ok := rec["ok"].(bool); ok && !okVal {
			status = "ERR"
		} else if errStr, ok := rec["error"].(string); ok && errStr != "" {
			status = "ERR"
		}
		durMs := ""
		if d, ok := rec["durationMs"].(float64); ok && d > 0 {
			durMs = fmt.Sprintf("%.0fms", d)
		}
		if target != "" {
			out = append(out, fmt.Sprintf("%s  %-16s  %-22s  %6s  %s", ts, op, target, durMs, status))
		} else {
			out = append(out, fmt.Sprintf("%s  %-16s  %-22s  %6s  %s", ts, op, "-", durMs, status))
		}
	}
	return out
}

type uiAuditEntry struct {
	Time       string `json:"time"`
	Operation  string `json:"operation"`
	Target     string `json:"target"`
	DurationMs int64  `json:"durationMs"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
}

func readRecentAuditEntries(logFile string, maxLines int) []uiAuditEntry {
	if logFile == "" || maxLines <= 0 {
		return []uiAuditEntry{}
	}
	f, err := os.Open(logFile)
	if err != nil {
		return []uiAuditEntry{}
	}
	defer f.Close()

	if st, err := f.Stat(); err == nil && st.Size() > 131072 {
		_, _ = f.Seek(-131072, io.SeekEnd)
	}
	var rawLines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			rawLines = append(rawLines, line)
		}
	}
	if len(rawLines) > maxLines {
		rawLines = rawLines[len(rawLines)-maxLines:]
	}

	out := make([]uiAuditEntry, 0, len(rawLines))
	for i := len(rawLines) - 1; i >= 0; i-- {
		var rec map[string]any
		if err := json.Unmarshal([]byte(rawLines[i]), &rec); err != nil {
			continue
		}
		ts, _ := rec["timestamp"].(string)
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = t.Local().Format("15:04:05")
		} else if len(ts) >= 19 {
			ts = ts[11:19]
		}
		op, _ := rec["operation"].(string)
		if op == "" {
			op, _ = rec["tool"].(string)
		}
		target := ""
		if args, ok := rec["args"].(map[string]any); ok {
			for _, k := range []string{"app", "url", "name", "filePath", "directoryPath", "taskName"} {
				if v, ok := args[k].(string); ok && v != "" {
					target = v
					break
				}
			}
		}
		isOK := true
		errMsg, _ := rec["error"].(string)
		if okVal, ok := rec["ok"].(bool); ok && !okVal {
			isOK = false
		} else if errMsg != "" {
			isOK = false
		}
		var durMs int64
		if d, ok := rec["durationMs"].(float64); ok && d > 0 {
			durMs = int64(d)
		}
		out = append(out, uiAuditEntry{
			Time:       ts,
			Operation:  op,
			Target:     target,
			DurationMs: durMs,
			OK:         isOK,
			Error:      errMsg,
		})
	}
	return out
}
