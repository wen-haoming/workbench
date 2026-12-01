//go:build darwin

package desktop

/*
#include "ui_darwin.h"
#include <stdlib.h>
*/
import "C"
import "sync"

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

var (
	uiProviderMu sync.RWMutex
	uiProvider   UIStateProvider
)

// RegisterUIProvider registers Control Center callbacks invoked by the native macOS UI.
func RegisterUIProvider(p UIStateProvider) {
	uiProviderMu.Lock()
	uiProvider = p
	uiProviderMu.Unlock()
}

// ShowControlCenter opens (or raises) the native macOS Control Center window.
func ShowControlCenter() {
	C.wb_ui_show_window()
}

// SetHUDEnabled enables or disables the floating AI-control HUD pill and click highlight.
func SetHUDEnabled(enabled bool) {
	C.wb_hud_set_enabled(C.bool(enabled))
}

// IsHUDEnabled returns whether the floating AI-control HUD is currently enabled.
func IsHUDEnabled() bool {
	return bool(C.wb_hud_is_enabled())
}

//export wb_go_ui_get_state_json
func wb_go_ui_get_state_json() *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.GetStateJSON
	uiProviderMu.RUnlock()
	if fn == nil {
		return C.CString("{}")
	}
	return C.CString(fn())
}

//export wb_go_ui_toggle_any_app
func wb_go_ui_toggle_any_app(enabled C.bool) {
	uiProviderMu.RLock()
	fn := uiProvider.ToggleAnyApp
	uiProviderMu.RUnlock()
	if fn != nil {
		fn(bool(enabled))
	}
}

//export wb_go_ui_toggle_hud
func wb_go_ui_toggle_hud(enabled C.bool) {
	SetHUDEnabled(bool(enabled))
	uiProviderMu.RLock()
	fn := uiProvider.ToggleHUD
	uiProviderMu.RUnlock()
	if fn != nil {
		fn(bool(enabled))
	}
}

//export wb_go_ui_emergency_stop
func wb_go_ui_emergency_stop() {
	uiProviderMu.RLock()
	fn := uiProvider.EmergencyStop
	uiProviderMu.RUnlock()
	if fn != nil {
		fn()
	}
}

//export wb_go_ui_list_projects_json
func wb_go_ui_list_projects_json() *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.ListProjectsJSON
	uiProviderMu.RUnlock()
	if fn == nil {
		return C.CString("[]")
	}
	return C.CString(fn())
}

//export wb_go_ui_save_project_json
func wb_go_ui_save_project_json(projectJSON *C.char) *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.SaveProjectJSON
	uiProviderMu.RUnlock()
	if fn == nil || projectJSON == nil {
		return C.CString(`{"ok":false,"error":"unavailable"}`)
	}
	return C.CString(fn(C.GoString(projectJSON)))
}

//export wb_go_ui_delete_project
func wb_go_ui_delete_project(projectID *C.char) C.bool {
	uiProviderMu.RLock()
	fn := uiProvider.DeleteProject
	uiProviderMu.RUnlock()
	if fn == nil || projectID == nil {
		return C.bool(false)
	}
	return C.bool(fn(C.GoString(projectID)))
}

//export wb_go_ui_launch_project_json
func wb_go_ui_launch_project_json(projectID *C.char, autoPaste C.bool) *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.LaunchProjectJSON
	uiProviderMu.RUnlock()
	if fn == nil || projectID == nil {
		return C.CString(`{"ok":false,"error":"unavailable"}`)
	}
	return C.CString(fn(C.GoString(projectID), bool(autoPaste)))
}

//export wb_go_ui_list_skills_json
func wb_go_ui_list_skills_json() *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.ListSkillsJSON
	uiProviderMu.RUnlock()
	if fn == nil {
		return C.CString("[]")
	}
	return C.CString(fn())
}

//export wb_go_ui_read_skill_json
func wb_go_ui_read_skill_json(name *C.char) *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.ReadSkillJSON
	uiProviderMu.RUnlock()
	if fn == nil || name == nil {
		return C.CString("{}")
	}
	return C.CString(fn(C.GoString(name)))
}

//export wb_go_ui_toggle_skill
func wb_go_ui_toggle_skill(name *C.char, enabled C.bool) C.bool {
	uiProviderMu.RLock()
	fn := uiProvider.ToggleSkill
	uiProviderMu.RUnlock()
	if fn == nil || name == nil {
		return C.bool(false)
	}
	return C.bool(fn(C.GoString(name), bool(enabled)))
}

//export wb_go_ui_preview_remote_skill_json
func wb_go_ui_preview_remote_skill_json(rawURL *C.char) *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.PreviewRemoteSkillJSON
	uiProviderMu.RUnlock()
	if fn == nil || rawURL == nil {
		return C.CString(`{"ok":false,"error":"unavailable"}`)
	}
	return C.CString(fn(C.GoString(rawURL)))
}

//export wb_go_ui_install_skill_json
func wb_go_ui_install_skill_json(name *C.char, sourceURL *C.char, content *C.char) *C.char {
	uiProviderMu.RLock()
	fn := uiProvider.InstallSkillJSON
	uiProviderMu.RUnlock()
	if fn == nil {
		return C.CString(`{"ok":false,"error":"unavailable"}`)
	}
	n, u, c := "", "", ""
	if name != nil {
		n = C.GoString(name)
	}
	if sourceURL != nil {
		u = C.GoString(sourceURL)
	}
	if content != nil {
		c = C.GoString(content)
	}
	return C.CString(fn(n, u, c))
}

//export wb_go_ui_delete_skill
func wb_go_ui_delete_skill(name *C.char) C.bool {
	uiProviderMu.RLock()
	fn := uiProvider.DeleteSkill
	uiProviderMu.RUnlock()
	if fn == nil || name == nil {
		return C.bool(false)
	}
	return C.bool(fn(C.GoString(name)))
}
