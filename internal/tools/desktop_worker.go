package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

const (
	desktopQueueName      = "desktop-requests"
	desktopSocketName     = "desktop.sock"
	desktopHeartbeatName  = "heartbeat.json"
	desktopShowUIOp       = "__show_ui"
	desktopShowUITrigger  = "show_ui.trigger"
	desktopHeartbeatTTL   = 6 * time.Second
	desktopRequestTimeout = 30 * time.Second
	desktopQueuePoll      = 30 * time.Millisecond
	desktopMaxRequest     = 64 * 1024
	desktopMaxResponse    = 16 * 1024 * 1024
)

// ErrDesktopWorkerAlreadyRunning indicates another Workbench desktop worker already holds worker.lock.
var ErrDesktopWorkerAlreadyRunning = errors.New("该配置的 Workbench 已经在运行")

var desktopJobName = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}\.(request|response)$`)

// NotifyDesktopWorkerShowUI asks an already-running desktop worker to open its Control Center window.
func NotifyDesktopWorkerShowUI(cfg *config.AppConfig) bool {
	if cfg == nil {
		return false
	}
	sockPath := desktopSocketPath(cfg)
	conn, err := net.DialTimeout("unix", sockPath, 350*time.Millisecond)
	if err == nil {
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
		job := desktopJob{
			Deadline: time.Now().Add(2 * time.Second),
			Args:     map[string]any{"operation": desktopShowUIOp},
		}
		if err := json.NewEncoder(conn).Encode(job); err == nil {
			if uc, ok := conn.(*net.UnixConn); ok {
				_ = uc.CloseWrite()
			}
			var res mcp.CallToolResult
			_ = json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&res)
			return true
		}
	}
	// Fallback: drop trigger file for file-queue poller
	dir := desktopQueue(cfg)
	if err := os.WriteFile(filepath.Join(dir, desktopShowUITrigger), []byte("1"), 0o600); err == nil {
		return true
	}
	return false
}

type desktopJob struct {
	Deadline time.Time      `json:"deadline"`
	Args     map[string]any `json:"args"`
}

type desktopHeartbeat struct {
	Updated       time.Time `json:"updated"`
	Accessibility bool      `json:"accessibility"`
	ScreenCapture bool      `json:"screenCapture"`
	Transport     string    `json:"transport,omitempty"`
}

func isDesktopOperation(op string) bool {
	switch op {
	case "desktop_apps", "desktop_windows", "desktop_open", "desktop_inspect", "desktop_action", "desktop_stop", "calculator_add":
		return true
	default:
		return false
	}
}

func desktopQueue(cfg *config.AppConfig) string {
	return filepath.Join(cfg.RootDir, desktopQueueName)
}

func desktopSocketPath(cfg *config.AppConfig) string {
	p := filepath.Join(desktopQueue(cfg), desktopSocketName)
	// macOS sockaddr_un.sun_path has a 104-byte limit; fall back to a short hashed /tmp path if needed.
	if len(p) > 96 {
		sum := sha256.Sum256([]byte(p))
		return filepath.Join("/tmp", "wb-"+hex.EncodeToString(sum[:6])+".sock")
	}
	return p
}

func writeDesktopJSON(directory, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(directory, ".workbench-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(directory, name))
}

func readDesktopJSON(root *os.Root, name string, limit int64, value any) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("桌面助手通信文件格式或大小不正确")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("桌面助手通信文件格式或大小不正确")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("桌面助手通信文件超出大小限制")
	}
	return json.Unmarshal(raw, value)
}

func desktopHelperHeartbeat(root *os.Root) (desktopHeartbeat, error) {
	var status desktopHeartbeat
	if err := readDesktopJSON(root, desktopHeartbeatName, 2048, &status); err != nil {
		return status, err
	}
	age := time.Since(status.Updated)
	if age < -time.Second || age > desktopHeartbeatTTL {
		return status, errors.New("桌面助手心跳已过期")
	}
	return status, nil
}

// remoteDesktopViaUDS executes a desktop operation over the sub-millisecond Unix Domain Socket.
// Returns (result, true) if UDS handled the request, or (_, false) if UDS is unavailable.
func (d *Dispatcher) remoteDesktopViaUDS(ctx context.Context, sockPath string, job desktopJob) (mcp.CallToolResult, bool) {
	dialer := net.Dialer{Timeout: 400 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return mcp.CallToolResult{}, false
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	go func() {
		<-ctx.Done()
		_ = conn.SetDeadline(time.Now())
	}()

	enc := json.NewEncoder(conn)
	if err := enc.Encode(job); err != nil {
		return mcp.ErrorResult(fmt.Sprintf("通过 UDS 发送桌面请求失败：%v", err)), true
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}

	var result mcp.CallToolResult
	dec := json.NewDecoder(io.LimitReader(conn, desktopMaxResponse))
	if err := dec.Decode(&result); err != nil {
		if ctx.Err() != nil {
			return mcp.ErrorResult("等待桌面助手超时或任务已取消，请重新观察窗口确认状态。"), true
		}
		return mcp.ErrorResult(fmt.Sprintf("读取 UDS 桌面助手结果失败：%v", err)), true
	}
	return result, true
}

func (d *Dispatcher) remoteDesktop(ctx context.Context, args map[string]any) mcp.CallToolResult {
	directory := desktopQueue(d.cfg)
	root, err := os.OpenRoot(directory)
	if err != nil {
		return mcp.ErrorResult("Workbench Desktop 未运行，请启动本机桌面助手。")
	}
	defer root.Close()
	if _, err := desktopHelperHeartbeat(root); err != nil {
		return mcp.ErrorResult("Workbench Desktop 未就绪，请检查本机桌面助手。")
	}

	ctx, cancel := context.WithTimeout(ctx, desktopRequestTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	job := desktopJob{Deadline: deadline, Args: args}

	// Fast path: Unix Domain Socket (<1ms IPC overhead)
	if res, handled := d.remoteDesktopViaUDS(ctx, desktopSocketPath(d.cfg), job); handled {
		return res
	}

	// Fallback: file-queue polling (compatible with older worker versions)
	return d.remoteDesktopViaFileQueue(ctx, directory, root, job)
}

func (d *Dispatcher) remoteDesktopViaFileQueue(ctx context.Context, directory string, root *os.Root, job desktopJob) mcp.CallToolResult {
	id := newUUID()
	request, response := id+".request", id+".response"
	defer root.Remove(request)
	defer root.Remove(response)
	if err := writeDesktopJSON(directory, request, job); err != nil {
		return mcp.ErrorResult(fmt.Sprintf("无法提交桌面助手请求：%v", err))
	}

	ticker := time.NewTicker(desktopQueuePoll)
	defer ticker.Stop()
	for {
		var result mcp.CallToolResult
		err := readDesktopJSON(root, response, desktopMaxResponse, &result)
		if err == nil {
			return result
		}
		if !errors.Is(err, os.ErrNotExist) {
			return mcp.ErrorResult(fmt.Sprintf("无法读取桌面助手结果：%v", err))
		}
		select {
		case <-ctx.Done():
			return mcp.ErrorResult("等待桌面助手超时或任务已取消，请重新观察窗口确认状态。")
		case <-ticker.C:
		}
	}
}
