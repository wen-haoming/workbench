//go:build darwin

package desktop

/*
#include "ui_darwin.h"
#include <stdlib.h>
*/
import "C"
import "sync"

// UIStateProvider supplies live status, safety toggles, and audit logs to the Control Center UI.
type UIStateProvider struct {
	GetStateJSON  func() string
	ToggleAnyApp  func(enabled bool)
	ToggleHUD     func(enabled bool)
	EmergencyStop func()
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
