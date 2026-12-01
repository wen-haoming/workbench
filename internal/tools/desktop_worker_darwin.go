//go:build darwin

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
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
		return errors.New("该配置的 Workbench Desktop 已经在运行")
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

	executeJob := func(job desktopJob) mcp.CallToolResult {
		op, _ := job.Args["operation"].(string)
		if !isDesktopOperation(op) {
			return mcp.ErrorResult("Workbench Desktop 仅接受桌面操作")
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
