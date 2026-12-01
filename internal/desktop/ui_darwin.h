#ifndef TETHER_DESKTOP_UI_DARWIN_H
#define TETHER_DESKTOP_UI_DARWIN_H

#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

// Called by wb_app_run_loop on main thread to register NSApplicationDelegate & NSStatusItem.
void wb_ui_setup(void);

// Opens (or brings to front) the modern 3-page Workbench Control Center window.
void wb_ui_show_window(void);

// Controls whether the floating AI-control HUD pill & click flash are enabled.
void wb_hud_set_enabled(bool enabled);
bool wb_hud_is_enabled(void);

// Callbacks implemented in Go (ui_darwin.go via //export).
extern char* wb_go_ui_get_state_json(void);
extern void wb_go_ui_toggle_any_app(bool enabled);
extern void wb_go_ui_toggle_hud(bool enabled);
extern void wb_go_ui_emergency_stop(void);

// Project Launcher callbacks
extern char* wb_go_ui_list_projects_json(void);
extern char* wb_go_ui_save_project_json(char* project_json);
extern bool wb_go_ui_delete_project(char* project_id);
extern char* wb_go_ui_launch_project_json(char* project_id, bool auto_paste);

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
