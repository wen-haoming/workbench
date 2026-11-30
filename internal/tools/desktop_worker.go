package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"tether/internal/config"
	"tether/internal/mcp"
)

const (
	desktopQueueName      = "desktop-requests"
	desktopHeartbeatName  = "heartbeat.json"
	desktopHeartbeatTTL   = 6 * time.Second
	desktopRequestTimeout = 30 * time.Second
	desktopQueuePoll      = 30 * time.Millisecond
	desktopMaxRequest     = 64 * 1024
	desktopMaxResponse    = 16 * 1024 * 1024
)

var desktopJobName = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}\.(request|response)$`)

type desktopJob struct {
	Deadline time.Time      `json:"deadline"`
	Args     map[string]any `json:"args"`
}

type desktopHeartbeat struct {
	Updated       time.Time `json:"updated"`
	Accessibility bool      `json:"accessibility"`
	ScreenCapture bool      `json:"screenCapture"`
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
	id := newUUID()
	request, response := id+".request", id+".response"
	defer root.Remove(request)
	defer root.Remove(response)
	if err := writeDesktopJSON(directory, request, desktopJob{Deadline: deadline, Args: args}); err != nil {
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
