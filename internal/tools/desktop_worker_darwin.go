//go:build darwin

package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/desktop"
	"tether/internal/mcp"
)

// RunDesktopWorker serves the desktop-only file queue in the user's graphical session.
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

	heartbeat := func() error {
		return writeDesktopJSON(dir, desktopHeartbeatName, desktopHeartbeat{
			Updated: time.Now(), Accessibility: desktop.AXIsTrusted(), ScreenCapture: desktop.ScreenCapturePreflight(),
		})
	}
	if err := heartbeat(); err != nil {
		return err
	}
	defer root.Remove(desktopHeartbeatName)

	poll := time.NewTicker(desktopQueuePoll)
	defer poll.Stop()
	health := time.NewTicker(2 * time.Second)
	defer health.Stop()
	var active <-chan struct{}
	var cancelActive context.CancelFunc
	for {
		select {
		case <-ctx.Done():
			if active != nil {
				<-active
			}
			return nil
		case <-active:
			active = nil
			cancelActive = nil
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
				op, _ := job.Args["operation"].(string)
				remaining := time.Until(job.Deadline)
				if remaining <= 0 || remaining > desktopRequestTimeout {
					_ = root.Remove(name)
					continue
				}
				replyName := name[:len(name)-len(".request")] + ".response"
				if !isDesktopOperation(op) {
					_ = root.Remove(name)
					_ = writeDesktopJSON(dir, replyName, mcp.ErrorResult("Workbench Desktop 仅接受桌面操作"))
					continue
				}
				if active != nil && op != "desktop_stop" {
					continue
				}
				if err := root.Remove(name); err != nil {
					continue
				}
				jobCtx, cancel := context.WithDeadline(ctx, job.Deadline)
				run := func() {
					defer cancel()
					if jobCtx.Err() == nil {
						_ = writeDesktopJSON(dir, replyName, d.Execute(jobCtx, job.Args))
					}
				}
				if op == "desktop_stop" {
					if cancelActive != nil {
						cancelActive()
					}
					run()
				} else {
					cancelActive = cancel
					done := make(chan struct{})
					active = done
					go func() {
						defer close(done)
						run()
					}()
				}
			}
		}
	}
}
