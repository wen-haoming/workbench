package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/desktop"
)

// CheckItem describes a single runtime health probe.
type CheckItem struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, error, skipped
	Detail string `json:"detail"`
}

// DoctorReport summarizes the local host environment, permissions, and legacy services.
type DoctorReport struct {
	OK          bool           `json:"ok"`
	Version     string         `json:"version"`
	Platform    string         `json:"platform"`
	ConfigPath  string         `json:"configPath"`
	RootDir     string         `json:"rootDir"`
	Permissions map[string]any `json:"permissions"`
	Checks      []CheckItem    `json:"checks"`
}

// RunDoctor inspects local configuration, system permissions, ego lite browser, and legacy services.
func RunDoctor(cfg *config.AppConfig, version string) DoctorReport {
	sandboxed := os.Getenv("APP_SANDBOX_CONTAINER_ID") != ""
	report := DoctorReport{
		OK:         true,
		Version:    version,
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
		ConfigPath: cfg.ConfigPath,
		RootDir:    cfg.RootDir,
		Permissions: map[string]any{
			"anyApp":              cfg.Permissions.AnyApp,
			"excludedApps":        cfg.Permissions.ExcludedApps,
			"fullAccess":          cfg.Permissions.FullAccess,
			"effectiveFullAccess": cfg.Permissions.FullAccess && !sandboxed,
			"hostSandboxed":       sandboxed,
		},
	}

	add := func(name, status, detail string) {
		report.Checks = append(report.Checks, CheckItem{Name: name, Status: status, Detail: detail})
		if status == "error" {
			report.OK = false
		}
	}

	if cfg.Permissions.FullAccess && sandboxed {
		add("sandbox_effective", "warn", "config.json 已开启 fullAccess，但当前进程运行在宿主沙盒中（APP_SANDBOX_CONTAINER_ID 非空），实际权限受宿主限制")
	} else if cfg.Permissions.FullAccess {
		add("full_access", "ok", "已开启 fullAccess（受当前 macOS 用户权限约束）")
	} else {
		add("full_access", "ok", fmt.Sprintf("白名单模式（allowed=%d, writable=%d, tasks=%d）", len(cfg.AllowedDirectories), len(cfg.WritableDirectories), len(cfg.Tasks)))
	}

	// ProjectCheck config
	if cfg.ProjectCheck == nil {
		add("project_check", "warn", "config.json 未配置 projectCheck（check_project 将不可用）")
	} else if _, ok := cfg.Tasks[cfg.ProjectCheck.TaskName]; !ok {
		add("project_check", "error", fmt.Sprintf("projectCheck.taskName=%q 未在 tasks 中登记", cfg.ProjectCheck.TaskName))
	} else {
		add("project_check", "ok", fmt.Sprintf("task=%s, doc=%s", cfg.ProjectCheck.TaskName, cfg.ProjectCheck.DocumentationURL))
	}

	// Browser (ego lite)
	if cfg.BrowserExecutable == "" {
		add("ego_lite_browser", "warn", "未配置 browserExecutable")
	} else if _, err := os.Stat(cfg.BrowserExecutable); err != nil {
		add("ego_lite_browser", "error", fmt.Sprintf("缺少 ego lite 浏览器可执行文件: %s", cfg.BrowserExecutable))
	} else if cfg.BrowserExecution == "worker" {
		hb := filepath.Join(cfg.RootDir, "browser-requests", "heartbeat")
		if info, err := os.Stat(hb); err == nil && time.Since(info.ModTime()) <= 8*time.Second {
			add("ego_lite_browser", "ok", fmt.Sprintf("ego lite worker mode (%s)", cfg.BrowserExecutable))
		} else {
			add("ego_lite_browser", "warn", "browserExecution=worker 但心跳缺失，建议改用 direct 按需模式")
		}
	} else {
		add("ego_lite_browser", "ok", fmt.Sprintf("ego lite direct mode (%s)", cfg.BrowserExecutable))
	}

	if runtime.GOOS != "darwin" {
		add("desktop", "skipped", "桌面控件与计算器仅支持 macOS")
		return report
	}

	accessibility := false
	screenCapture := false
	if cfg.DesktopExecution == "worker" {
		root, err := os.OpenRoot(desktopQueue(cfg))
		if err != nil {
			add("desktop_worker", "error", "Workbench Desktop 尚未启动")
		} else {
			status, err := desktopHelperHeartbeat(root)
			root.Close()
			if err != nil {
				add("desktop_worker", "error", "Workbench Desktop 心跳缺失或过期")
			} else {
				add("desktop_worker", "ok", "Workbench Desktop 心跳正常")
				accessibility, screenCapture = status.Accessibility, status.ScreenCapture
			}
		}
	} else {
		accessibility, screenCapture = desktop.AXIsTrusted(), desktop.ScreenCapturePreflight()
	}
	if accessibility {
		add("macos_accessibility", "ok", "已授予辅助功能权限（AXIsProcessTrusted=true）")
	} else {
		add("macos_accessibility", "error", "未授予辅助功能权限：请在系统设置 -> 隐私与安全性 -> 辅助功能中勾选 Workbench Desktop.app，或运行 `workbench setup --prompt-permissions` 触发引导，授权后执行 `launchctl kickstart -k \"gui/$(id -u)/local.workbench.desktop\"`")
	}
	if screenCapture {
		add("macos_screen_recording", "ok", "已授予屏幕录制权限（ScreenCaptureKit 可用）")
	} else {
		add("macos_screen_recording", "warn", "窗口截图需要授权屏幕录制")
	}

	// Desktop mode
	if cfg.Permissions.AnyApp {
		add("desktop_scope", "ok", fmt.Sprintf("Any App 已开启（排除 %d 个应用）", len(cfg.Permissions.ExcludedApps)))
	} else {
		add("desktop_scope", "ok", fmt.Sprintf("白名单模式（%d 个应用）", len(cfg.DesktopApplications)))
	}

	// Legacy service checks (Node ai-lib-local-bridge, local.tether.*, Peekaboo)
	if home, err := os.UserHomeDir(); err == nil {
		legacyDir := filepath.Join(home, ".local", "share", "ai-lib-local-bridge")
		if _, err := os.Stat(legacyDir); err == nil {
			add("legacy_node_workbench", "warn", fmt.Sprintf("检测到旧版 Node Workbench 目录: %s（新连接端到端验收后可停用并归档）", legacyDir))
		}
	}
	if out, err := exec.Command("/bin/launchctl", "list").Output(); err == nil {
		lines := strings.Split(string(out), "\n")
		var legacyLabels []string
		for _, line := range lines {
			if strings.Contains(line, "local.tether.") || strings.Contains(line, "ai-lib-local-bridge") {
				fields := strings.Fields(line)
				if len(fields) >= 3 {
					legacyLabels = append(legacyLabels, fields[2])
				}
			}
		}
		if len(legacyLabels) > 0 {
			add("legacy_launch_agents", "warn", fmt.Sprintf("检测到旧后台服务仍在运行: %s（新连接验收后可停用）", strings.Join(legacyLabels, ", ")))
		} else {
			add("legacy_launch_agents", "ok", "未检测到运行中的旧 local.tether.* 或 ai-lib-local-bridge 服务")
		}
	}

	return report
}
