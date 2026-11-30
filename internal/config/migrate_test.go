package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInitOrMigrateConfigPreservesAuthScope(t *testing.T) {
	tmp := t.TempDir()
	legacyPath := filepath.Join(tmp, "legacy.json")
	targetPath := filepath.Join(tmp, "new", "config.json")

	legacy := map[string]any{
		"allowedDirectories":  []string{"/Users/demo/project-a"},
		"writableDirectories": []string{"/Users/demo/project-a/out"},
		"desktopApplications": []string{"com.apple.TextEdit"},
		"peekabooExecutable":  "/opt/homebrew/bin/peekaboo",
		"logFile":             "/Users/demo/.local/share/ai-lib-local-bridge/logs/mcp-audit.jsonl",
		"tasks": map[string]any{
			"git_status": map[string]any{
				"description": "git status",
				"command":     "/usr/bin/git",
				"args":        []string{"status"},
				"cwd":         "/Users/demo/project-a",
			},
		},
		"projectCheck": map[string]any{
			"taskName":         "git_status",
			"documentationUrl": "https://nodejs.org/en/about/previous-releases",
		},
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(legacyPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	source, err := InitOrMigrateConfig(InitOptions{
		TargetPath:        targetPath,
		MigrateFromPath:   legacyPath,
		EnableDesktop:     true,
		EnableBrowserWork: true,
	})
	if err != nil {
		t.Fatalf("InitOrMigrateConfig failed: %v", err)
	}
	if source != "migrated:"+legacyPath {
		t.Fatalf("unexpected source: %s", source)
	}

	migratedRaw, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(migratedRaw, &got); err != nil {
		t.Fatal(err)
	}

	if _, hasPeekaboo := got["peekabooExecutable"]; hasPeekaboo {
		t.Fatalf("expected deprecated peekabooExecutable to be removed")
	}

	// Existing desktopApplications must be preserved rather than overwritten.
	apps := got["desktopApplications"].([]any)
	if len(apps) != 1 || apps[0] != "com.apple.TextEdit" {
		t.Fatalf("expected preserved desktopApplications, got: %v", apps)
	}
	// Existing projectCheck must be preserved.
	pc := got["projectCheck"].(map[string]any)
	if pc["taskName"] != "git_status" {
		t.Fatalf("expected preserved projectCheck, got: %v", pc)
	}
	// Log file should be reset to new runtime dir.
	if got["logFile"] != "./logs/mcp-audit.jsonl" {
		t.Fatalf("expected reset logFile, got: %v", got["logFile"])
	}
	if got["browserExecution"] != "worker" {
		t.Fatalf("expected browserExecution=worker, got: %v", got["browserExecution"])
	}
	perms := got["permissions"].(map[string]any)
	if perms["anyApp"] != false || perms["fullAccess"] != false {
		t.Fatalf("expected default permissions false, got: %v", perms)
	}
}

func TestIsAppAllowed(t *testing.T) {
	cfg := &AppConfig{
		DesktopApplications: []string{"com.apple.TextEdit"},
		Permissions: PermissionsConfig{
			AnyApp:       false,
			ExcludedApps: []string{"com.1password.1password"},
		},
	}
	if ok, _ := cfg.IsAppAllowed("com.apple.TextEdit"); !ok {
		t.Fatalf("expected TextEdit allowed in allowlist mode")
	}
	if ok, _ := cfg.IsAppAllowed("com.apple.Safari"); ok {
		t.Fatalf("expected Safari rejected in allowlist mode")
	}

	cfg.Permissions.AnyApp = true
	if ok, _ := cfg.IsAppAllowed("com.apple.Safari"); !ok {
		t.Fatalf("expected Safari allowed in anyApp mode")
	}
	if ok, _ := cfg.IsAppAllowed("com.1password.1password"); ok {
		t.Fatalf("expected excluded app rejected in anyApp mode")
	}
}
