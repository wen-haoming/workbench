#ifndef TETHER_DESKTOP_UI_DARWIN_H
#define TETHER_DESKTOP_UI_DARWIN_H

#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

// Called by wb_app_run_loop on main thread to register NSApplicationDelegate & NSStatusItem.
void wb_ui_setup(void);

// Opens (or brings to front) the 4-module Workbench Control Center window.
void wb_ui_show_window(void);

// Controls whether the floating AI-control HUD pill & click flash are enabled.
void wb_hud_set_enabled(bool enabled);
bool wb_hud_is_enabled(void);

// Callbacks implemented in Go (ui_darwin.go via //export).
extern char* wb_go_ui_get_state_json(void);
extern void wb_go_ui_toggle_any_app(bool enabled);
extern void wb_go_ui_toggle_hud(bool enabled);
extern void wb_go_ui_emergency_stop(void);

#ifdef __cplusplus
}
#endif

#endif
