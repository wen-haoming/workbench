package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

var bundleIDRegex = regexp.MustCompile(`^[A-Za-z0-9.-]{3,140}$`)

// TaskConfig defines a pre-registered local executable task.
type TaskConfig struct {
	Description string   `json:"description"`
	Command     string   `json:"command"`
	Args        []string `json:"args,omitempty"`
	Cwd         string   `json:"cwd"`
	TimeoutMs   int      `json:"timeoutMs,omitempty"`
}

// ProjectCheckConfig defines the default pre-commit / project check workflow.
type ProjectCheckConfig struct {
	TaskName         string `json:"taskName"`
	DocumentationURL string `json:"documentationUrl,omitempty"`
}

// PermissionsConfig controls local-only capability toggles (cannot be enabled by chat/tool args).
type PermissionsConfig struct {
	AnyApp       bool     `json:"anyApp,omitempty"`
	ExcludedApps []string `json:"excludedApps,omitempty"`
	FullAccess   bool     `json:"fullAccess,omitempty"`
}

// AppConfig holds the validated runtime configuration for Workbench/Tether.
type AppConfig struct {
	AllowedDirectories  []string              `json:"allowedDirectories"`
	WritableDirectories []string              `json:"writableDirectories,omitempty"`
	DesktopApplications []string              `json:"desktopApplications,omitempty"`
	Permissions         PermissionsConfig     `json:"permissions,omitempty"`
	PeekabooExecutable  string                `json:"peekabooExecutable,omitempty"` // Deprecated; ignored at runtime
	BrowserExecutable   string                `json:"browserExecutable,omitempty"`
	BrowserExecution    string                `json:"browserExecution,omitempty"`
	DesktopExecution    string                `json:"desktopExecution,omitempty"`
	LogFile             string                `json:"logFile,omitempty"`
	MaxReadBytes        int64                 `json:"maxReadBytes,omitempty"`
	Tasks               map[string]TaskConfig `json:"tasks,omitempty"`
	ProjectCheck        *ProjectCheckConfig   `json:"projectCheck,omitempty"`

	// Runtime metadata (not serialized)
	ConfigPath string `json:"-"`
	RootDir    string `json:"-"`
}

// DefaultRuntimeDir returns the platform-appropriate user runtime directory.
func DefaultRuntimeDir() string {
	if runtime.GOOS == "windows" {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			return filepath.Join(localAppData, "workbench")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "AppData", "Local", "workbench")
		}
		return "workbench"
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "workbench")
	}
	return "workbench"
}

// FindConfigPath resolves the config.json location in priority order:
// explicit flag -> WORKBENCH_CONFIG_PATH -> TETHER_CONFIG_PATH -> MCP_CONFIG_PATH -> exe dir -> cwd -> default runtime dir -> legacy dirs.
func FindConfigPath(explicit string) (string, error) {
	candidates := make([]string, 0, 12)
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if env := os.Getenv("WORKBENCH_CONFIG_PATH"); env != "" {
		candidates = append(candidates, env)
	}
	if env := os.Getenv("TETHER_CONFIG_PATH"); env != "" {
		candidates = append(candidates, env)
	}
	if env := os.Getenv("MCP_CONFIG_PATH"); env != "" {
		candidates = append(candidates, env)
	}
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exe = realExe
		}
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "config.json"))
		candidates = append(candidates, filepath.Join(exeDir, "gemini-config.json"))
		candidates = append(candidates, filepath.Join(filepath.Dir(exeDir), "config.json"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "config.json"))
	}
	candidates = append(candidates, filepath.Join(DefaultRuntimeDir(), "config.json"))
	candidates = append(candidates, filepath.Join(DefaultRuntimeDir(), "gemini-config.json"))
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "share", "tether", "gemini-config.json"))
		candidates = append(candidates, filepath.Join(home, ".local", "share", "tether", "config.json"))
		candidates = append(candidates, filepath.Join(home, ".local", "share", "ai-lib-local-bridge", "config.json"))
	}

	for _, c := range candidates {
		abs, err := filepath.Abs(expandHome(c))
		if err != nil {
			continue
		}
		if info, err := os.Stat(abs); err == nil && !info.IsDir() {
			return abs, nil
		}
	}
	return "", fmt.Errorf("未找到 config.json（可通过 --config 或 WORKBENCH_CONFIG_PATH / TETHER_CONFIG_PATH 指定）")
}

// Load reads, validates, and normalizes config.json.
func Load(explicitPath string) (*AppConfig, error) {
	cfgPath, err := FindConfigPath(explicitPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败 (%s): %w", cfgPath, err)
	}

	var cfg AppConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败 (%s): %w", cfgPath, err)
	}

	baseDir := filepath.Dir(cfgPath)
	cfg.ConfigPath = cfgPath
	cfg.RootDir = baseDir

	if len(cfg.AllowedDirectories) == 0 && !cfg.Permissions.FullAccess {
		return nil, errors.New("config.json: allowedDirectories 至少需要包含一个目录（或开启 permissions.fullAccess）")
	}

	resolvePath := func(value string) string {
		expanded := expandHome(value)
		if filepath.IsAbs(expanded) {
			return filepath.Clean(expanded)
		}
		return filepath.Clean(filepath.Join(baseDir, expanded))
	}

	for i, d := range cfg.AllowedDirectories {
		if strings.TrimSpace(d) == "" {
			return nil, errors.New("config.json: allowedDirectories 不能包含空路径")
		}
		cfg.AllowedDirectories[i] = resolvePath(d)
	}
	for i, d := range cfg.WritableDirectories {
		if strings.TrimSpace(d) == "" {
			return nil, errors.New("config.json: writableDirectories 不能包含空路径")
		}
		cfg.WritableDirectories[i] = resolvePath(d)
	}

	for _, appID := range cfg.DesktopApplications {
		if !bundleIDRegex.MatchString(appID) {
			return nil, fmt.Errorf("config.json: 无效的 desktopApplications 标识: %s", appID)
		}
	}
	for _, appID := range cfg.Permissions.ExcludedApps {
		if !bundleIDRegex.MatchString(appID) {
			return nil, fmt.Errorf("config.json: 无效的 permissions.excludedApps 标识: %s", appID)
		}
	}

	if cfg.BrowserExecutable != "" {
		cfg.BrowserExecutable = resolvePath(cfg.BrowserExecutable)
	}
	if cfg.DesktopExecution == "" {
		cfg.DesktopExecution = "direct"
	}
	if cfg.DesktopExecution != "direct" && cfg.DesktopExecution != "worker" {
		return nil, fmt.Errorf("config.json: desktopExecution 只能是 direct 或 worker，当前为: %s", cfg.DesktopExecution)
	}
	if cfg.BrowserExecution == "" {
		cfg.BrowserExecution = "direct"
	}
	if cfg.BrowserExecution != "direct" && cfg.BrowserExecution != "worker" {
		return nil, fmt.Errorf("config.json: browserExecution 只能是 direct 或 worker，当前为: %s", cfg.BrowserExecution)
	}

	if cfg.LogFile == "" {
		cfg.LogFile = filepath.Join(baseDir, "logs", "mcp-audit.jsonl")
	} else {
		cfg.LogFile = resolvePath(cfg.LogFile)
	}

	if cfg.MaxReadBytes == 0 {
		cfg.MaxReadBytes = 262144
	}
	if cfg.MaxReadBytes < 1024 || cfg.MaxReadBytes > 5242880 {
		return nil, fmt.Errorf("config.json: maxReadBytes 必须在 1024 到 5242880 之间")
	}

	if cfg.Tasks == nil {
		cfg.Tasks = map[string]TaskConfig{}
	}
	for name, task := range cfg.Tasks {
		if strings.TrimSpace(task.Description) == "" {
			return nil, fmt.Errorf("config.json: 任务 %q 缺少 description", name)
		}
		if !filepath.IsAbs(expandHome(task.Command)) {
			return nil, fmt.Errorf("config.json: 任务 %q 的 command 必须使用绝对路径", name)
		}
		task.Command = expandHome(task.Command)
		if strings.TrimSpace(task.Cwd) == "" {
			return nil, fmt.Errorf("config.json: 任务 %q 缺少 cwd", name)
		}
		task.Cwd = resolvePath(task.Cwd)
		if task.TimeoutMs == 0 {
			task.TimeoutMs = 30000
		}
		if task.TimeoutMs < 1000 || task.TimeoutMs > 300000 {
			return nil, fmt.Errorf("config.json: 任务 %q 的 timeoutMs 必须在 1000 到 300000 之间", name)
		}
		cfg.Tasks[name] = task
	}

	if cfg.ProjectCheck != nil {
		if strings.TrimSpace(cfg.ProjectCheck.TaskName) == "" {
			return nil, errors.New("config.json: projectCheck.taskName 不能为空")
		}
		if cfg.ProjectCheck.DocumentationURL != "" &&
			!strings.HasPrefix(cfg.ProjectCheck.DocumentationURL, "http://") &&
			!strings.HasPrefix(cfg.ProjectCheck.DocumentationURL, "https://") {
			return nil, errors.New("config.json: projectCheck.documentationUrl 必须使用 http:// 或 https://")
		}
	}

	return &cfg, nil
}

// IsAppAllowed checks whether a macOS bundle ID is permitted under current local config.
func (c *AppConfig) IsAppAllowed(bundleID string) (bool, string) {
	if !bundleIDRegex.MatchString(bundleID) {
		return false, fmt.Sprintf("无效的应用 Bundle ID: %s", bundleID)
	}
	if c.Permissions.AnyApp {
		if slices.Contains(c.Permissions.ExcludedApps, bundleID) {
			return false, fmt.Sprintf("应用 %s 已被 permissions.excludedApps 排除", bundleID)
		}
		return true, ""
	}
	if len(c.DesktopApplications) == 0 {
		return false, "桌面控制未启用（desktopApplications 为空且 permissions.anyApp 为 false）。"
	}
	if !slices.Contains(c.DesktopApplications, bundleID) {
		return false, fmt.Sprintf("应用 %s 不在 desktopApplications 白名单中（如需控制任意应用，请在本机 config.json 中开启 permissions.anyApp）", bundleID)
	}
	return true, ""
}

// ResolveAllowedPath checks that targetPath exists and resolves inside allowedDirs.
func ResolveAllowedPath(targetPath string, allowedDirs []string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", errors.New("路径不能为空")
	}
	abs, err := filepath.Abs(expandHome(targetPath))
	if err != nil {
		return "", fmt.Errorf("解析路径失败: %w", err)
	}
	realTarget, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("路径不存在或无法解析: %s", targetPath)
	}

	for _, allowed := range allowedDirs {
		realAllowed := allowed
		if evaluated, err := filepath.EvalSymlinks(allowed); err == nil {
			realAllowed = evaluated
		}
		if isSubPath(realAllowed, realTarget) {
			return realTarget, nil
		}
	}

	return "", fmt.Errorf("路径不在允许的白名单目录内: %s", targetPath)
}

// ResolveFullAccessPath resolves an arbitrary existing path when permissions.fullAccess is enabled.
func ResolveFullAccessPath(targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", errors.New("路径不能为空")
	}
	abs, err := filepath.Abs(expandHome(targetPath))
	if err != nil {
		return "", fmt.Errorf("解析路径失败: %w", err)
	}
	realTarget, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("路径不存在或无法解析: %s", targetPath)
	}
	return realTarget, nil
}

func isSubPath(base, target string) bool {
	if runtime.GOOS == "windows" {
		base = strings.ToLower(filepath.Clean(base))
		target = strings.ToLower(filepath.Clean(target))
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// UpdateAnyApp atomically updates permissions.anyApp in configPath while preserving all other fields.
func UpdateAnyApp(configPath string, enabled bool) error {
	if strings.TrimSpace(configPath) == "" {
		return errors.New("configPath 不能为空")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	perms, ok := doc["permissions"].(map[string]any)
	if !ok || perms == nil {
		perms = map[string]any{}
	}
	perms["anyApp"] = enabled
	doc["permissions"] = perms

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := configPath + ".tmp-ui"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, configPath)
}
