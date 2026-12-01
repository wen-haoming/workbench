package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/desktop"
	"tether/internal/mcp"
	"tether/internal/setup"
	"tether/internal/tools"
)

const version = "0.5.0"

func init() {
	// Ensure goroutine 1 stays on OS thread 0 (macOS AppKit main thread) for --desktop-worker HUD.
	runtime.LockOSThread()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "workbench: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 && filepath.Base(os.Args[0]) == "workbench-desktop" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		args = []string{"--config", filepath.Join(home, ".local", "share", "workbench", "config.json"), "--desktop-worker"}
	}

	fs := flag.NewFlagSet("workbench", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "Path to config.json")
	toolName := fs.String("tool-name", "workbench", "Exposed MCP tool name in single-tool mode (default: workbench)")
	toolMode := fs.String("tool-mode", "domain", "MCP tool exposure mode: domain (default, split tools) or single (legacy unified workbench tool)")
	desktopWorker := fs.Bool("desktop-worker", false, "Run the macOS graphical desktop helper")
	browserWorker := fs.Bool("browser-worker", false, "Run optional background browser queue worker")
	showVersion := fs.Bool("version", false, "Print version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *showVersion {
		fmt.Printf("workbench %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}

	rest := fs.Args()

	if len(rest) > 0 && (rest[0] == "version" || rest[0] == "-v") {
		fmt.Printf("workbench %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	if len(rest) > 0 && (rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help") {
		printUsage()
		return nil
	}

	if len(rest) > 0 && rest[0] == "setup" {
		sfs := flag.NewFlagSet("setup", flag.ContinueOnError)
		cfgTarget := sfs.String("config", *configPath, "Target config.json path")
		runtimeDir := sfs.String("runtime-dir", "", "Target runtime directory")
		desktopFlag := sfs.Bool("desktop", true, "Install/update macOS Workbench Desktop LaunchAgent")
		anyApp := sfs.Bool("any-app", false, "Enable permissions.anyApp")
		fullAccess := sfs.Bool("full-access", false, "Enable permissions.fullAccess")
		promptPerm := sfs.Bool("prompt-permissions", false, "Trigger macOS Accessibility permission prompt")
		createCert := sfs.Bool("create-signing-cert", false, "Create & trust a persistent local code-signing cert so rebuilds keep macOS TCC permissions")
		retireLegacy := sfs.Bool("retire-legacy", true, "Remove legacy local.tether.* / ai-lib-local-bridge agents")
		if err := sfs.Parse(rest[1:]); err != nil {
			return err
		}
		opts := setup.Options{
			ConfigPath:        *cfgTarget,
			RuntimeDir:        *runtimeDir,
			Desktop:           *desktopFlag,
			PromptPermissions: *promptPerm,
			CreateSigningCert: *createCert,
			RetireLegacy:      *retireLegacy,
		}
		sfs.Visit(func(f *flag.Flag) {
			if f.Name == "any-app" {
				v := *anyApp
				opts.AnyApp = &v
			}
			if f.Name == "full-access" {
				v := *fullAccess
				opts.FullAccess = &v
			}
		})
		return setup.Run(opts, version)
	}

	if len(rest) > 0 && rest[0] == "uninstall" {
		ufs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
		purge := ufs.Bool("purge", false, "Also delete runtime config and logs")
		if err := ufs.Parse(rest[1:]); err != nil {
			return err
		}
		return setup.Uninstall(*purge)
	}

	if len(rest) > 0 && rest[0] == "init-config" {
		ifs := flag.NewFlagSet("init-config", flag.ContinueOnError)
		target := ifs.String("target", "", "Target config.json path")
		migrateFrom := ifs.String("migrate-from", "", "Optional legacy config.json to migrate from")
		template := ifs.String("template", "", "Default config.json template path")
		enableDesktop := ifs.Bool("desktop", false, "Enable desktop applications defaults if empty")
		enableDesktopWorker := ifs.Bool("desktop-worker", false, "Set desktopExecution=worker")
		enableBrowserWorker := ifs.Bool("browser-worker", false, "Set browserExecution=worker")
		browser := ifs.String("browser", "", "Browser executable path")
		anyApp := ifs.Bool("any-app", false, "Enable permissions.anyApp")
		fullAccess := ifs.Bool("full-access", false, "Enable permissions.fullAccess")
		if err := ifs.Parse(rest[1:]); err != nil {
			return err
		}
		opts := config.InitOptions{
			TargetPath:        *target,
			MigrateFromPath:   *migrateFrom,
			TemplatePath:      *template,
			EnableDesktop:     *enableDesktop,
			EnableBrowserWork: *enableBrowserWorker,
			EnableDesktopWork: *enableDesktopWorker,
			BrowserPath:       *browser,
		}
		ifs.Visit(func(f *flag.Flag) {
			if f.Name == "any-app" {
				v := *anyApp
				opts.AnyApp = &v
			}
			if f.Name == "full-access" {
				v := *fullAccess
				opts.FullAccess = &v
			}
		})
		src, err := config.InitOrMigrateConfig(opts)
		if err != nil {
			return err
		}
		fmt.Printf("config ready (%s): %s\n", src, *target)
		return nil
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	if *desktopWorker {
		runtime.LockOSThread()
		workerCtx, cancelWorker := context.WithCancel(ctx)
		defer cancelWorker()
		errCh := make(chan error, 1)
		go func() {
			err := tools.RunDesktopWorker(workerCtx, cfg)
			cancelWorker()
			errCh <- err
		}()
		desktop.RunAppLoop(workerCtx)
		err := <-errCh
		if errors.Is(err, tools.ErrDesktopWorkerAlreadyRunning) {
			tools.NotifyDesktopWorkerShowUI(cfg)
			return nil
		}
		return err
	}

	if *browserWorker {
		return tools.RunBrowserWorker(ctx, cfg)
	}

	// Default mode (no subcommand) or explicit "mcp" subcommand: run MCP stdio server.
	if len(rest) == 0 || rest[0] == "mcp" {
		logger, err := audit.New(cfg.LogFile)
		if err != nil {
			return fmt.Errorf("初始化审计日志失败: %w", err)
		}
		dispatcher := tools.NewDispatcher(cfg, logger)
		dispatcher.SetToolName(*toolName)
		srv := mcp.NewServer("Workbench", version)
		toolNameExplicit := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "tool-name" {
				toolNameExplicit = true
			}
		})
		if *toolMode == "single" || (toolNameExplicit && *toolMode == "domain" && *toolName != "workbench") {
			srv.RegisterTool(dispatcher.ToolDefinition(), dispatcher.Execute)
		} else {
			dispatcher.RegisterDomainTools(srv)
		}
		return srv.Serve(ctx, os.Stdin, os.Stdout)
	}

	if rest[0] == "doctor" {
		report := tools.RunDoctor(cfg, version)
		out, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(out))
		if !report.OK {
			os.Exit(1)
		}
		return nil
	}

	if rest[0] == "config" {
		out, _ := json.MarshalIndent(map[string]any{
			"version":          version,
			"platform":         runtime.GOOS + "/" + runtime.GOARCH,
			"configPath":       cfg.ConfigPath,
			"rootDir":          cfg.RootDir,
			"logFile":          cfg.LogFile,
			"runtimeDir":       config.DefaultRuntimeDir(),
			"permissions":      cfg.Permissions,
			"taskCount":        len(cfg.Tasks),
			"desktopApps":      cfg.DesktopApplications,
			"desktopExecution": cfg.DesktopExecution,
			"hasBrowser":       cfg.BrowserExecutable != "",
			"hasCheck":         cfg.ProjectCheck != nil,
		}, "", "  ")
		fmt.Println(string(out))
		return nil
	}

	logger, err := audit.New(cfg.LogFile)
	if err != nil {
		return fmt.Errorf("初始化审计日志失败: %w", err)
	}
	dispatcher := tools.NewDispatcher(cfg, logger)
	dispatcher.SetToolName(*toolName)

	opArgs, err := parseCLISubcommand(rest)
	if err != nil {
		return err
	}
	res := dispatcher.Execute(ctx, opArgs)
	for _, item := range res.Content {
		if item.Type == "text" {
			fmt.Println(item.Text)
		} else if item.Type == "image" {
			fmt.Printf("[image %s, %d base64 bytes]\n", item.MimeType, len(item.Data))
		}
	}
	if res.IsError {
		os.Exit(1)
	}
	return nil
}

func parseCLISubcommand(args []string) (map[string]any, error) {
	switch args[0] {
	case "check":
		return map[string]any{"operation": "check_project"}, nil

	case "exec":
		var raw []byte
		var err error
		if len(args) >= 2 {
			raw = []byte(args[1])
		} else {
			raw, err = io.ReadAll(os.Stdin)
			if err != nil {
				return nil, err
			}
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("解析 exec JSON 失败: %w", err)
		}
		return m, nil

	case "files":
		if len(args) < 2 {
			return nil, fmt.Errorf("用法: workbench files <list|read|write> ...")
		}
		switch args[1] {
		case "list":
			if len(args) < 3 {
				return nil, fmt.Errorf("用法: workbench files list <directoryPath>")
			}
			return map[string]any{"operation": "list_allowed_files", "directoryPath": args[2]}, nil
		case "read":
			if len(args) < 3 {
				return nil, fmt.Errorf("用法: workbench files read <filePath>")
			}
			return map[string]any{"operation": "read_allowed_file", "filePath": args[2]}, nil
		case "write":
			wfs := flag.NewFlagSet("files write", flag.ContinueOnError)
			overwrite := wfs.Bool("overwrite", false, "Allow overwriting an existing regular file")
			text := wfs.String("text", "", "Text content (reads stdin if omitted)")
			if err := wfs.Parse(args[2:]); err != nil {
				return nil, err
			}
			if wfs.NArg() < 1 {
				return nil, fmt.Errorf("用法: workbench files write [--overwrite] [--text <content>] <filePath>")
			}
			content := *text
			if content == "" {
				stat, _ := os.Stdin.Stat()
				if stat != nil && (stat.Mode()&os.ModeCharDevice) == 0 {
					b, err := io.ReadAll(os.Stdin)
					if err != nil {
						return nil, err
					}
					content = string(b)
				}
			}
			return map[string]any{
				"operation": "write_allowed_file",
				"filePath":  wfs.Arg(0),
				"text":      content,
				"overwrite": *overwrite,
			}, nil
		default:
			return nil, fmt.Errorf("未知 files 子命令: %s", args[1])
		}

	case "tasks":
		if len(args) < 2 || args[1] == "list" {
			return map[string]any{"operation": "list_tasks"}, nil
		}
		if args[1] == "run" && len(args) >= 3 {
			return map[string]any{"operation": "run_task", "taskName": args[2]}, nil
		}
		return nil, fmt.Errorf("用法: workbench tasks list | workbench tasks run <taskName>")

	case "http":
		if len(args) < 2 {
			return nil, fmt.Errorf("用法: workbench http <url> [GET|POST|...]")
		}
		m := map[string]any{"operation": "http_request", "url": args[1]}
		if len(args) >= 3 {
			m["method"] = args[2]
		}
		return m, nil

	case "browser":
		if len(args) < 2 {
			return nil, fmt.Errorf("用法: workbench browser read <url>")
		}
		if args[1] == "read" && len(args) >= 3 {
			return map[string]any{"operation": "browser_read", "url": args[2]}, nil
		}
		return nil, fmt.Errorf("交互式浏览器会话请使用 exec '<json>' 或 MCP 模式")

	case "desktop":
		if len(args) < 2 || args[1] == "apps" {
			return map[string]any{"operation": "desktop_apps"}, nil
		}
		if args[1] == "windows" {
			m := map[string]any{"operation": "desktop_windows"}
			if len(args) >= 3 {
				m["app"] = args[2]
			}
			return m, nil
		}
		if args[1] == "open" && len(args) >= 3 {
			return map[string]any{"operation": "desktop_open", "app": args[2]}, nil
		}
		if args[1] == "inspect" && len(args) >= 3 {
			return map[string]any{"operation": "desktop_inspect", "app": args[2]}, nil
		}
		if args[1] == "stop" {
			return map[string]any{"operation": "desktop_stop"}, nil
		}
		return nil, fmt.Errorf("用法: workbench desktop apps|windows|open <bundleId>|inspect <bundleId>|stop")

	case "calc":
		if len(args) < 3 {
			return nil, fmt.Errorf("用法: workbench calc <left> <right>")
		}
		left, err := strconv.Atoi(args[1])
		if err != nil {
			return nil, fmt.Errorf("无效整数 left: %s", args[1])
		}
		right, err := strconv.Atoi(args[2])
		if err != nil {
			return nil, fmt.Errorf("无效整数 right: %s", args[2])
		}
		return map[string]any{"operation": "calculator_add", "left": left, "right": right}, nil

	default:
		return nil, fmt.Errorf("未知子命令: %s（运行 help 查看用法）", args[0])
	}
}

func printUsage() {
	fmt.Printf(`Workbench %s — 原生 Go 本地 MCP 与 Computer-Use 运行时

用法:
  workbench [--config <path>]                  启动 MCP stdio 服务端（默认，工具名 workbench）
  workbench setup [--desktop] [--any-app] [--full-access] [--create-signing-cert] [--prompt-permissions]
                                               一键安装/更新本机二进制、配置与 macOS 桌面助手
  workbench uninstall [--purge]                卸载桌面助手与 LaunchAgent
  workbench doctor                             检查运行版本、系统权限、桌面助手和 ego lite
  workbench mcp                                显式启动 MCP stdio 服务端
  workbench config                             查看当前配置与权限模式
  workbench check                              运行已预设的项目检查（check_project）
  workbench http <url> [method]                轻量级纯 Go HTTP 请求（毫秒级）
  workbench files list|read|write              文件读写（受白名单或 fullAccess 控制）
  workbench tasks list|run <taskName>          运行已登记任务
  workbench browser read <url>                 单次打开并读取网页（ego lite）
  workbench desktop apps|windows|open|inspect|stop  原生 macOS 桌面控制
  workbench calc <left> <right>                原生计算器加法（macOS）
  workbench exec '<json>'                      直接执行任意统一 workbench 操作 JSON
`, version)
}
