//go:build !darwin

package setup

import (
	"fmt"
	"path/filepath"

	"tether/internal/config"
	"tether/internal/tools"
)

// Options configures `workbench setup`.
type Options struct {
	ConfigPath        string
	RuntimeDir        string
	Desktop           bool
	AnyApp            *bool
	FullAccess        *bool
	PromptPermissions bool
	CreateSigningCert bool
	RetireLegacy      bool
}

// Run initializes local Workbench config on non-macOS platforms.
func Run(opts Options, version string) error {
	runtimeDir := opts.RuntimeDir
	if runtimeDir == "" {
		runtimeDir = config.DefaultRuntimeDir()
	}
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		cfgPath = filepath.Join(runtimeDir, "gemini-config.json")
	}
	src, err := config.InitOrMigrateConfig(config.InitOptions{
		TargetPath: cfgPath,
		AnyApp:     opts.AnyApp,
		FullAccess: opts.FullAccess,
	})
	if err != nil {
		return err
	}
	fmt.Printf("配置已就绪 (%s): %s\n", src, cfgPath)
	if cfg, err := config.Load(cfgPath); err == nil {
		report := tools.RunDoctor(cfg, version)
		fmt.Printf("自检状态: ok=%v (%s)\n", report.OK, report.Platform)
	}
	return nil
}

// Uninstall prints cleanup guidance on non-macOS platforms.
func Uninstall(_ bool) error {
	fmt.Println("非 macOS 平台无后台桌面服务，直接删除可执行文件与配置目录即可。")
	return nil
}
