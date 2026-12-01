//go:build darwin

package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tether/internal/config"
	"tether/internal/desktop"
)

// TestBenchmarkWorkerIPC_UDSVsFileQueue compares the Unix Domain Socket (desktop.sock)
// transport against the legacy 30ms file-queue polling fallback.
func TestBenchmarkWorkerIPC_UDSVsFileQueue(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.AppConfig{
		RootDir:          dir,
		LogFile:          filepath.Join(dir, "audit.jsonl"),
		DesktopExecution: "worker",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- RunDesktopWorker(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("worker stopped with error: %v", err)
		}
	})

	// Wait for worker heartbeat
	qDir := desktopQueue(cfg)
	hbPath := filepath.Join(qDir, desktopHeartbeatName)
	for {
		if _, err := os.Stat(hbPath); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("worker heartbeat did not become ready")
		case <-time.After(10 * time.Millisecond):
		}
	}

	root, err := os.OpenRoot(qDir)
	if err != nil {
		t.Fatalf("open queue root: %v", err)
	}
	defer root.Close()

	hb, err := desktopHelperHeartbeat(root)
	if err != nil {
		t.Fatalf("read heartbeat: %v", err)
	}
	t.Logf("Desktop worker ready: transport=%s accessibility=%v screenCapture=%v",
		hb.Transport, hb.Accessibility, hb.ScreenCapture)

	d := NewDispatcher(cfg, nil)
	const iters = 10

	// 1. Measure default remoteDesktop path (UDS when available, else file queue)
	defaultStart := time.Now()
	for i := 0; i < iters; i++ {
		res := d.remoteDesktop(ctx, map[string]any{"operation": "desktop_stop"})
		if res.IsError {
			t.Fatalf("remoteDesktop desktop_stop failed: %+v", res)
		}
	}
	defaultAvg := time.Since(defaultStart) / iters

	// 2. Measure explicit file-queue polling fallback
	fqStart := time.Now()
	for i := 0; i < iters; i++ {
		job := desktopJob{
			Deadline: time.Now().Add(desktopRequestTimeout),
			Args:     map[string]any{"operation": "desktop_stop"},
		}
		res := d.remoteDesktopViaFileQueue(ctx, qDir, root, job)
		if res.IsError {
			t.Fatalf("file-queue desktop_stop failed: %+v", res)
		}
	}
	fqAvg := time.Since(fqStart) / iters

	t.Logf("IPC Benchmark (%d iters): default(%s) avg = %v | file-queue avg = %v",
		iters, hb.Transport, defaultAvg, fqAvg)

	if hb.Transport == "uds" {
		speedup := float64(fqAvg) / float64(defaultAvg)
		t.Logf("UDS speedup over file-queue polling: %.1fx", speedup)
		if defaultAvg >= fqAvg {
			t.Errorf("expected UDS (%v) to be faster than file-queue polling (%v)", defaultAvg, fqAvg)
		}
	} else {
		t.Logf("note: UDS bind unavailable in current sandboxed test environment; verified automatic file-queue fallback")
	}
}

// TestHUDCallsSafeWithoutRunLoop verifies that ShowControlHUD / HideControlHUD / FlashControlPoint
// are safe no-ops in headless CLI or unit-test processes where NSApp is not running.
func TestHUDCallsSafeWithoutRunLoop(t *testing.T) {
	desktop.ShowControlHUD("Workbench · AI 操控中 · 测试")
	desktop.FlashControlPoint(100, 100)
	desktop.HideControlHUD()
}

// TestDesktopSocketPathRespectsMacOSLimit verifies that long RootDir paths are hashed into /tmp
// so macOS sockaddr_un.sun_path (104-byte limit) is never exceeded.
func TestDesktopSocketPathRespectsMacOSLimit(t *testing.T) {
	shortCfg := &config.AppConfig{RootDir: "/tmp/wb"}
	if got := desktopSocketPath(shortCfg); got != "/tmp/wb/desktop-requests/desktop.sock" {
		t.Fatalf("unexpected short socket path: %s", got)
	}
	longRoot := "/Users/very-long-username/Library/Application Support/SomeDeeplyNestedDirectory/workbench-runtime"
	longCfg := &config.AppConfig{RootDir: longRoot}
	got := desktopSocketPath(longCfg)
	if len(got) > 96 {
		t.Fatalf("socket path exceeds safe macOS limit (%d > 96): %s", len(got), got)
	}
	if filepath.Dir(got) != "/tmp" {
		t.Fatalf("expected hashed fallback in /tmp, got: %s", got)
	}
}

// TestEdgeCaseSafetyBoundaries verifies boundary thresholds for cursor takeover and visual diffing.
func TestEdgeCaseSafetyBoundaries(t *testing.T) {
	if isUserCursorTakeover(100, 100, 279, 100) {
		t.Fatal("179pt movement should not trigger takeover")
	}
	if !isUserCursorTakeover(100, 100, 281, 100) {
		t.Fatal("181pt movement should trigger takeover")
	}
	if pngVisualChanged([]byte("not-a-png"), []byte("also-not-a-png")) {
		t.Fatal("invalid PNG bytes should return false safely without panicking")
	}
}
