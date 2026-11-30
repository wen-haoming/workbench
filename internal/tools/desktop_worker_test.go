//go:build darwin

package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tether/internal/config"
)

func TestDesktopWorkerRoutesDesktopOperationsOnly(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.AppConfig{
		RootDir: dir, LogFile: filepath.Join(dir, "audit.jsonl"), DesktopExecution: "worker",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- RunDesktopWorker(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("worker stopped with error: %v", err)
		}
	})
	for {
		if _, err := os.Stat(filepath.Join(desktopQueue(cfg), desktopHeartbeatName)); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("worker did not become ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	d := NewDispatcher(cfg, nil)
	invalid := d.remoteDesktop(ctx, map[string]any{"operation": "list_tasks"})
	if !invalid.IsError || !strings.Contains(invalid.Content[0].Text, "仅接受桌面操作") {
		t.Fatalf("desktop queue accepted a non-desktop operation: %+v", invalid)
	}
	valid := d.Execute(ctx, map[string]any{"operation": "desktop_stop"})
	if valid.IsError || !strings.Contains(valid.Content[0].Text, "已停止") {
		t.Fatalf("desktop operation did not complete through the worker: %+v", valid)
	}
}
