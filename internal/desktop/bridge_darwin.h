#ifndef TETHER_DESKTOP_BRIDGE_H
#define TETHER_DESKTOP_BRIDGE_H

#include <stdint.h>
#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

// Permission checks
bool wb_ax_is_trusted(void);
bool wb_ax_request_trust_prompt(void);
bool wb_screen_capture_preflight(void);

// App discovery & activation
// Returns newly allocated JSON string (caller must free with free()).
char* wb_list_running_apps_json(void);
int wb_frontmost_pid(void);
bool wb_activate_pid(int pid);
bool wb_open_bundle_id(const char* bundle_id);
// Resolves an app display name or bundle ID to a canonical bundle ID.
// Returns newly allocated string (caller must free with free()) or NULL if not found.
char* wb_resolve_app_bundle_id(const char* name_or_bundle_id);

// System clipboard (NSPasteboard)
// wb_clipboard_get_text returns newly allocated UTF-8 string (caller must free) or NULL.
char* wb_clipboard_get_text(void);
bool wb_clipboard_set_text(const char* text);

// Window discovery
// Returns newly allocated JSON string (caller must free with free()).
char* wb_list_windows_json(int target_pid);
bool wb_window_exists(uint32_t window_id, int* out_pid);
bool wb_is_point_occluded(uint32_t window_id, double screen_x, double screen_y);

// Accessibility tree inspection & actions
// Returns newly allocated JSON string (caller must free with free()).
char* wb_inspect_window_ax_json(int pid, uint32_t window_id, int max_elements);
bool wb_ax_press_path(int pid, uint32_t window_id, const int* path, int path_len, char* err_buf, int err_buf_len);
bool wb_ax_set_value_path(int pid, uint32_t window_id, const int* path, int path_len, const char* value, char* err_buf, int err_buf_len);
bool wb_ax_focus_path(int pid, uint32_t window_id, const int* path, int path_len, char* err_buf, int err_buf_len);
bool wb_ax_click_menu_path(int pid, const char** items, int count, char* err_buf, int err_buf_len);

// Core Graphics cursor, input & emergency stop
bool wb_cg_get_cursor_pos(double* out_x, double* out_y);
bool wb_cg_warp_cursor(double screen_x, double screen_y);
bool wb_cg_hover(double screen_x, double screen_y);
bool wb_cg_click(double screen_x, double screen_y);
bool wb_cg_double_click(double screen_x, double screen_y);
bool wb_cg_right_click(double screen_x, double screen_y);
bool wb_cg_drag(double from_x, double from_y, double to_x, double to_y);
bool wb_cg_type_unicode(const uint16_t* utf16, int length);
bool wb_cg_press_key(uint16_t keycode, uint64_t flags);
bool wb_cg_press_key_pid(int pid, uint16_t keycode, uint64_t flags);
bool wb_cg_scroll(double screen_x, double screen_y, int32_t delta_y, int32_t delta_x);
bool wb_cg_is_escape_pressed(void);

// ScreenCaptureKit / CG window screenshot (PNG bytes)
// Caller must free(*out_png).
bool wb_capture_window_png(uint32_t window_id, uint8_t** out_png, int* out_len, int* out_px_w, int* out_px_h, double* out_scale, char* err_buf, int err_buf_len);

// Native Vision.framework OCR on PNG bytes.
// Returns newly allocated JSON array string (caller must free with free()).
char* wb_vision_ocr_png_json(const uint8_t* png_bytes, int png_len, double win_x, double win_y, double win_w, double win_h);

// AppKit main runloop & floating AI-control HUD indicator
void wb_app_run_loop(void);
void wb_app_stop_loop(void);
void wb_hud_show(const char* status_text);
void wb_hud_hide(void);
void wb_hud_flash_point(double screen_x, double screen_y);

#ifdef __cplusplus
}
#endif

#endif
