package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// InitOptions controls idempotent config creation and legacy config migration.
type InitOptions struct {
	TargetPath        string
	MigrateFromPath   string
	TemplatePath      string
	EnableDesktop     bool
	EnableBrowserWork bool
	EnableDesktopWork bool
	BrowserPath       string
	AnyApp            *bool
	FullAccess        *bool
}

// InitOrMigrateConfig creates or updates target config.json while preserving existing authorization scopes.
func InitOrMigrateConfig(opts InitOptions) (string, error) {
	if opts.TargetPath == "" {
		return "", fmt.Errorf("缺少 target 配置路径")
	}
	if err := os.MkdirAll(filepath.Dir(opts.TargetPath), 0o700); err != nil {
		return "", err
	}

	source := "template"
	var raw []byte
	var err error

	if data, rerr := os.ReadFile(opts.TargetPath); rerr == nil {
		raw = data
		source = "existing"
	} else if opts.MigrateFromPath != "" {
		if data, merr := os.ReadFile(opts.MigrateFromPath); merr == nil {
			raw = data
			source = "migrated:" + opts.MigrateFromPath
		}
	}
	if raw == nil {
		if opts.TemplatePath == "" {
			return "", fmt.Errorf("未找到已有配置且缺少默认模板路径")
		}
		raw, err = os.ReadFile(opts.TemplatePath)
		if err != nil {
			return "", fmt.Errorf("读取模板配置失败: %w", err)
		}
	}

	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", fmt.Errorf("解析配置 JSON 失败: %w", err)
	}

	// Ensure logs stay inside the new runtime directory when migrating.
	if source != "existing" {
		cfg["logFile"] = "./logs/mcp-audit.jsonl"
	}

	// Remove deprecated peekabooExecutable when migrating or initializing.
	delete(cfg, "peekabooExecutable")

	// Apply desktop options while preserving any existing desktopApplications allowlist.
	if opts.EnableDesktop {
		apps, _ := cfg["desktopApplications"].([]any)
		if len(apps) == 0 {
			cfg["desktopApplications"] = []string{
				"com.apple.TextEdit",
				"com.apple.calculator",
				"com.apple.Preview",
			}
		}
	}

	// Preserve or initialize permissions block.
	perms, _ := cfg["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{
			"anyApp":     false,
			"fullAccess": false,
		}
	}
	if opts.AnyApp != nil {
		perms["anyApp"] = *opts.AnyApp
	}
	if opts.FullAccess != nil {
		perms["fullAccess"] = *opts.FullAccess
	}
	cfg["permissions"] = perms

	// Apply browser executable if present on disk; remove stale default placeholder if missing.
	if opts.BrowserPath != "" {
		if _, err := os.Stat(opts.BrowserPath); err == nil {
			if existing, _ := cfg["browserExecutable"].(string); existing == "" || existing == "~/.local/bin/ego-browser" {
				cfg["browserExecutable"] = opts.BrowserPath
			}
		} else if existing, _ := cfg["browserExecutable"].(string); existing == "~/.local/bin/ego-browser" || existing == opts.BrowserPath {
			delete(cfg, "browserExecutable")
		}
	}

	if opts.EnableDesktopWork {
		cfg["desktopExecution"] = "worker"
	}
	if opts.EnableBrowserWork {
		cfg["browserExecution"] = "worker"
	}

	// Ensure a default projectCheck exists if tasks has a valid fallback and none is configured yet.
	if _, hasCheck := cfg["projectCheck"]; !hasCheck {
		if tasks, ok := cfg["tasks"].(map[string]any); ok {
			if _, ok := tasks["health_check"]; ok {
				cfg["projectCheck"] = map[string]any{
					"taskName":         "health_check",
					"documentationUrl": "https://go.dev/doc/devel/release",
				}
			}
		}
	}

	formatted, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	formatted = append(formatted, '\n')

	tmp := opts.TargetPath + ".tmp"
	if err := os.WriteFile(tmp, formatted, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, opts.TargetPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return source, nil
}
