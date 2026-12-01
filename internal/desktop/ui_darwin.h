#ifndef TETHER_DESKTOP_UI_DARWIN_H
#define TETHER_DESKTOP_UI_DARWIN_H

#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

// Called by wb_app_run_loop on main thread to register NSApplicationDelegate & NSStatusItem.
void wb_ui_setup(void);

// Opens (or brings to front) the 3-tab Workbench Control Center window.
void wb_ui_show_window(void);

// Controls whether the floating AI-control HUD pill & click flash are enabled.
void wb_hud_set_enabled(bool enabled);
bool wb_hud_is_enabled(void);

// Callbacks implemented in Go (ui_darwin.go via //export).
extern char* wb_go_ui_get_state_json(void);
extern void wb_go_ui_toggle_any_app(bool enabled);
extern void wb_go_ui_toggle_hud(bool enabled);
extern void wb_go_ui_emergency_stop(void);

// Session Vault callbacks
extern char* wb_go_ui_list_sessions_json(char* query);
extern char* wb_go_ui_read_session_json(char* session_id);
extern bool wb_go_ui_delete_session(char* session_id);

// Skill Hub callbacks
extern char* wb_go_ui_list_skills_json(void);
extern char* wb_go_ui_read_skill_json(char* name);
extern bool wb_go_ui_toggle_skill(char* name, bool enabled);
extern char* wb_go_ui_preview_remote_skill_json(char* url);
extern char* wb_go_ui_install_skill_json(char* name, char* source_url, char* content);
extern bool wb_go_ui_delete_skill(char* name);

#ifdef __cplusplus
}
#endif

#endif
