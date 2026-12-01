//go:build darwin

package setup

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"tether/internal/config"
	"tether/internal/desktop"
	"tether/internal/tools"
)

//go:embed assets/Workbench.icns
var appIconICNS []byte

const (
	desktopAgentLabel    = "local.workbench.desktop"
	desktopAppName       = "Workbench.app"
	legacyDesktopAppName = "Workbench Desktop.app"
	desktopExecName      = "workbench-desktop"
	localSigningCertCN   = "Workbench Local Signing"
	bundleStampRelPath   = "Contents/Resources/workbench-bundle.stamp"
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

const infoPlistTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleDisplayName</key><string>Workbench</string>
<key>CFBundleName</key><string>Workbench</string>
<key>CFBundleExecutable</key><string>workbench-desktop</string>
<key>CFBundleIdentifier</key><string>local.workbench.desktop</string>
<key>CFBundleIconFile</key><string>Workbench</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSUIElement</key><true/>
</dict></plist>
`

// Run installs or upgrades the local Workbench binary, config, and macOS Desktop LaunchAgent.
func Run(opts Options, version string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	runtimeDir := opts.RuntimeDir
	if runtimeDir == "" {
		runtimeDir = config.DefaultRuntimeDir()
	}
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		defaultCfg := filepath.Join(runtimeDir, "config.json")
		legacyGeminiCfg := filepath.Join(runtimeDir, "gemini-config.json")
		if _, err := os.Stat(defaultCfg); err == nil {
			cfgPath = defaultCfg
		} else if _, err := os.Stat(legacyGeminiCfg); err == nil {
			cfgPath = legacyGeminiCfg
		} else {
			cfgPath = defaultCfg
		}
	}

	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(runtimeDir, "logs"), 0o700); err != nil {
		return err
	}

	if opts.CreateSigningCert {
		if err := ensureLocalSigningCert(home); err != nil {
			return fmt.Errorf("创建本地代码签名证书失败: %w", err)
		}
	}

	// 1. Copy current executable into runtimeDir/workbench if running from another location
	selfExec, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位当前可执行文件: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(selfExec); err == nil {
		selfExec = resolved
	}
	targetBin := filepath.Join(runtimeDir, "workbench")
	if !sameFile(selfExec, targetBin) {
		if err := copyFileAtomic(selfExec, targetBin, 0o755); err != nil {
			return fmt.Errorf("同步可执行文件到 %s 失败: %w", targetBin, err)
		}
		fmt.Printf("已更新本地二进制: %s\n", targetBin)
	}

	// 2. Initialize or migrate config.json (preserving existing user rules)
	initOpts := config.InitOptions{
		TargetPath:        cfgPath,
		EnableDesktop:     opts.Desktop,
		EnableDesktopWork: opts.Desktop,
		AnyApp:            opts.AnyApp,
		FullAccess:        opts.FullAccess,
		BrowserPath:       filepath.Join(home, ".local", "bin", "ego-browser"),
	}
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		for _, legacy := range []string{
			filepath.Join(home, ".local", "share", "tether", "gemini-config.json"),
			filepath.Join(home, ".local", "share", "tether", "config.json"),
			filepath.Join(home, ".local", "share", "ai-lib-local-bridge", "config.json"),
		} {
			if _, err := os.Stat(legacy); err == nil {
				initOpts.MigrateFromPath = legacy
				break
			}
		}
	}
	src, err := config.InitOrMigrateConfig(initOpts)
	if err != nil {
		return fmt.Errorf("初始化配置失败: %w", err)
	}
	fmt.Printf("配置已就绪 (%s): %s\n", src, cfgPath)

	// 3. Install/update ~/Applications/Workbench Desktop.app & LaunchAgent on macOS
	if opts.Desktop {
		if err := installDesktopWorker(home, runtimeDir, targetBin, cfgPath); err != nil {
			return err
		}
	}

	// 4. Legacy LaunchAgent cleanup
	if opts.RetireLegacy {
		retireLegacyAgents(home)
	}

	// 5. Optional native macOS Accessibility permission prompt
	if opts.PromptPermissions {
		trusted := desktop.RequestAXTrustPrompt()
		if trusted {
			fmt.Println("辅助功能权限已就绪。")
		} else {
			fmt.Println("已触发 macOS 辅助功能授权引导，请在系统设置中勾选 Workbench.app。")
		}
	}

	// 6. Run built-in doctor summary
	cfg, err := config.Load(cfgPath)
	if err == nil {
		report := tools.RunDoctor(cfg, version)
		fmt.Printf("\n自检状态: ok=%v (%s)\n", report.OK, report.Platform)
		for _, c := range report.Checks {
			fmt.Printf("  [%s] %s: %s\n", c.Status, c.Name, c.Detail)
		}
	}

	fmt.Printf("\nGemini 本地 MCP 配置：\n  命令: %s\n  参数: --config %s\n", targetBin, cfgPath)
	return nil
}

// Uninstall stops and removes the macOS LaunchAgent and Workbench.app.
func Uninstall(purgeConfig bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	agentPlist := filepath.Join(home, "Library", "LaunchAgents", desktopAgentLabel+".plist")
	appDir := filepath.Join(home, "Applications", desktopAppName)
	legacyAppDir := filepath.Join(home, "Applications", legacyDesktopAppName)

	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+desktopAgentLabel).Run()
	_ = os.Remove(agentPlist)
	_ = os.RemoveAll(appDir)
	_ = os.RemoveAll(legacyAppDir)
	fmt.Printf("已卸载桌面助手与 LaunchAgent (%s)\n", desktopAgentLabel)

	if purgeConfig {
		runtimeDir := config.DefaultRuntimeDir()
		_ = os.RemoveAll(runtimeDir)
		fmt.Printf("已清理运行目录: %s\n", runtimeDir)
	}
	return nil
}

func findSigningIdentity() string {
	if env := strings.TrimSpace(os.Getenv("WORKBENCH_CODESIGN_IDENTITY")); env != "" {
		return env
	}
	out, err := exec.Command("/usr/bin/security", "find-identity", "-v", "-p", "codesigning").Output()
	if err != nil {
		return "-"
	}
	lines := strings.Split(string(out), "\n")
	var devID, appleDev string
	for _, line := range lines {
		q1 := strings.IndexByte(line, '"')
		q2 := strings.LastIndexByte(line, '"')
		if q1 < 0 || q2 <= q1 {
			continue
		}
		name := line[q1+1 : q2]
		if name == localSigningCertCN {
			return name
		}
		if devID == "" && strings.HasPrefix(name, "Developer ID Application:") {
			devID = name
		}
		if appleDev == "" && strings.HasPrefix(name, "Apple Development:") {
			appleDev = name
		}
	}
	if devID != "" {
		return devID
	}
	if appleDev != "" {
		return appleDev
	}
	return "-"
}

// ensureLocalSigningCert creates & trusts a self-signed Code Signing certificate in the user's
// Login Keychain so future rebuilds preserve macOS TCC Accessibility & Screen Recording grants.
func ensureLocalSigningCert(home string) error {
	if findSigningIdentity() != "-" {
		fmt.Printf("已检测到可用签名证书: %s\n", findSigningIdentity())
		return nil
	}
	tmpDir, err := os.MkdirTemp("", "wb-cert-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	extCfg := filepath.Join(tmpDir, "ext.cnf")
	cfgBody := fmt.Sprintf(`[req]
distinguished_name = dn
x509_extensions = codesign
prompt = no

[dn]
CN = %s

[codesign]
basicConstraints = CA:false
keyUsage = digitalSignature
extendedKeyUsage = codeSigning
`, localSigningCertCN)
	if err := os.WriteFile(extCfg, []byte(cfgBody), 0o600); err != nil {
		return err
	}

	keyPath := filepath.Join(tmpDir, "key.pem")
	certPath := filepath.Join(tmpDir, "cert.pem")
	p12Path := filepath.Join(tmpDir, "cert.p12")

	if out, err := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
		"-keyout", keyPath, "-out", certPath, "-days", "3650", "-config", extCfg).CombinedOutput(); err != nil {
		return fmt.Errorf("openssl 生成证书失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("openssl", "pkcs12", "-export", "-legacy",
		"-inkey", keyPath, "-in", certPath, "-out", p12Path, "-passout", "pass:workbench").CombinedOutput(); err != nil {
		// Retry without -legacy on LibreSSL / older OpenSSL
		if out2, err2 := exec.Command("openssl", "pkcs12", "-export",
			"-inkey", keyPath, "-in", certPath, "-out", p12Path, "-passout", "pass:workbench").CombinedOutput(); err2 != nil {
			return fmt.Errorf("openssl pkcs12 打包失败: %v (%s / %s)", err, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}

	keychain := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	if out, err := exec.Command("/usr/bin/security", "import", p12Path, "-k", keychain, "-P", "workbench",
		"-T", "/usr/bin/codesign", "-T", "/usr/bin/security").CombinedOutput(); err != nil {
		return fmt.Errorf("导入钥匙串失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("/usr/bin/security", "add-trusted-cert", "-d", "-r", "trustRoot",
		"-p", "codeSign", "-k", keychain, certPath).CombinedOutput(); err != nil {
		return fmt.Errorf("信任签名证书失败（需输入开机密码授权）: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("已创建并信任本地代码签名证书: %s（后续重编译将不再重置 macOS 辅助功能授权）\n", localSigningCertCN)
	return nil
}

func installDesktopWorker(home, runtimeDir, binaryPath, configPath string) error {
	appsDir := filepath.Join(home, "Applications")
	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		return err
	}

	appDir := filepath.Join(appsDir, desktopAppName)
	execPath := filepath.Join(appDir, "Contents", "MacOS", desktopExecName)
	stampPath := filepath.Join(appDir, bundleStampRelPath)
	agentPath := filepath.Join(agentsDir, desktopAgentLabel+".plist")
	domain := fmt.Sprintf("gui/%d", os.Getuid())

	identity := findSigningIdentity()
	wantStamp, stampErr := computeBundleStamp(binaryPath, identity)

	// Reuse existing signed bundle only when source binary SHA-256, Info.plist, and signing identity all match.
	needsBundleRebuild := true
	if stampErr == nil {
		if existingStamp, err := os.ReadFile(stampPath); err == nil && string(existingStamp) == wantStamp {
			if exec.Command("/usr/bin/codesign", "--verify", "--strict", appDir).Run() == nil {
				needsBundleRebuild = false
			}
		}
	}

	if needsBundleRebuild {
		stageDir, err := os.MkdirTemp(appsDir, ".workbench-desktop-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stageDir)

		stageMacOS := filepath.Join(stageDir, "Contents", "MacOS")
		stageRes := filepath.Join(stageDir, "Contents", "Resources")
		if err := os.MkdirAll(stageMacOS, 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(stageRes, 0o755); err != nil {
			return err
		}
		if err := copyFileAtomic(binaryPath, filepath.Join(stageMacOS, desktopExecName), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stageRes, "Workbench.icns"), appIconICNS, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stageDir, "Contents", "Info.plist"), []byte(infoPlistTemplate), 0o644); err != nil {
			return err
		}
		if stampErr == nil {
			if err := os.WriteFile(filepath.Join(stageDir, bundleStampRelPath), []byte(wantStamp), 0o644); err != nil {
				return err
			}
		}

		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", identity, "--identifier", desktopAgentLabel, stageDir).CombinedOutput(); err != nil {
			return fmt.Errorf("codesign 失败: %v (%s)", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("/usr/bin/codesign", "--verify", "--strict", stageDir).CombinedOutput(); err != nil {
			return fmt.Errorf("codesign 校验失败: %v (%s)", err, strings.TrimSpace(string(out)))
		}

		_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+desktopAgentLabel).Run()
		if _, err := os.Stat(appDir); err == nil {
			_ = os.RemoveAll(appDir)
		}
		legacyAppDir := filepath.Join(appsDir, legacyDesktopAppName)
		if _, err := os.Stat(legacyAppDir); err == nil {
			_ = os.RemoveAll(legacyAppDir)
		}
		if err := os.Rename(stageDir, appDir); err != nil {
			return fmt.Errorf("安装 %s 失败: %w", appDir, err)
		}
		if identity == "-" {
			fmt.Printf("已安装并临时签名桌面助手: %s（提示：运行 `workbench setup --desktop --create-signing-cert` 可创建持久本地证书，避免重编译后重新授权）\n", appDir)
		} else {
			fmt.Printf("已安装并签名桌面助手（证书 %s）: %s\n", identity, appDir)
		}
	} else {
		fmt.Printf("桌面助手二进制与签名证书未变化（%s），保留已有授权: %s\n", identity, appDir)
	}

	stderrLog := filepath.Join(runtimeDir, "logs", "desktop-worker.stderr.log")
	agentXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array>
  <string>%s</string>
  <string>--config</string>
  <string>%s</string>
  <string>--desktop-worker</string>
</array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, desktopAgentLabel, execPath, configPath, stderrLog)

	if err := os.WriteFile(agentPath, []byte(agentXML), 0o600); err != nil {
		return fmt.Errorf("写入 LaunchAgent 失败: %w", err)
	}

	bootTime := time.Now()
	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+desktopAgentLabel).Run()
	_ = exec.Command("/bin/launchctl", "enable", domain+"/"+desktopAgentLabel).Run()
	if out, err := exec.Command("/bin/launchctl", "bootstrap", domain, agentPath).CombinedOutput(); err != nil {
		if out2, err2 := exec.Command("/bin/launchctl", "kickstart", "-k", domain+"/"+desktopAgentLabel).CombinedOutput(); err2 != nil {
			return fmt.Errorf("启动 LaunchAgent 失败: %v (%s / %s)", err, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}

	// Wait briefly for the newly launched worker to write its first heartbeat before running doctor
	hbPath := filepath.Join(runtimeDir, "desktop-requests", "heartbeat.json")
	for i := 0; i < 25; i++ {
		if info, err := os.Stat(hbPath); err == nil && !info.ModTime().Before(bootTime.Add(-1*time.Second)) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Printf("已启动后台桌面助手服务: %s/%s\n", domain, desktopAgentLabel)
	return nil
}

func retireLegacyAgents(home string) {
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	agentsDir := filepath.Join(home, "Library", "LaunchAgents")
	labels := []string{
		"local.tether.browser-worker",
		"local.tether.peekaboo-worker",
		"local.ailib.peekaboo-bridge",
		"local.ailib.browser-worker",
	}
	for _, label := range labels {
		_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+label).Run()
		_ = os.Remove(filepath.Join(agentsDir, label+".plist"))
	}
}

func sameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func computeBundleStamp(binaryPath, identity string) (string, error) {
	f, err := os.Open(binaryPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	plistSum := sha256.Sum256([]byte(infoPlistTemplate))
	iconSum := sha256.Sum256(appIconICNS)
	return fmt.Sprintf("binary=%s\nidentity=%s\nplist=%s\nicon=%s\n",
		hex.EncodeToString(h.Sum(nil)),
		identity,
		hex.EncodeToString(plistSum[:]),
		hex.EncodeToString(iconSum[:]),
	), nil
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp-" + strconv.Itoa(os.Getpid())
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
