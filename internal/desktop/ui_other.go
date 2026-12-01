//go:build !darwin

package desktop

// UIStateProvider supplies live status, safety toggles, project cards, and skills to the Control Center UI.
type UIStateProvider struct {
	GetStateJSON           func() string
	ToggleAnyApp           func(enabled bool)
	ToggleHUD              func(enabled bool)
	EmergencyStop          func()
	ListProjectsJSON       func() string
	SaveProjectJSON        func(projectJSON string) string
	DeleteProject          func(id string) bool
	LaunchProjectJSON      func(id string, autoPaste bool) string
	ListSkillsJSON         func() string
	ReadSkillJSON          func(name string) string
	ToggleSkill            func(name string, enabled bool) bool
	PreviewRemoteSkillJSON func(url string) string
	InstallSkillJSON       func(name, sourceURL, content string) string
	DeleteSkill            func(name string) bool
}

// RegisterUIProvider registers Control Center callbacks (no-op on non-macOS platforms).
func RegisterUIProvider(_ UIStateProvider) {}

// ShowControlCenter opens the Control Center window (no-op on non-macOS platforms).
func ShowControlCenter() {}

// SetHUDEnabled enables or disables the floating AI-control HUD (no-op on non-macOS platforms).
func SetHUDEnabled(_ bool) {}

// IsHUDEnabled returns whether the floating AI-control HUD is enabled.
func IsHUDEnabled() bool { return false }
