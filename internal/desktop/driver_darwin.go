//go:build darwin

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework ApplicationServices -framework CoreGraphics -framework ScreenCaptureKit -framework ImageIO -framework UniformTypeIdentifiers -framework Vision
#include "bridge_darwin.h"
#include <stdlib.h>
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// AXIsTrusted returns whether the current process has macOS Accessibility permission.
func AXIsTrusted() bool {
	return bool(C.wb_ax_is_trusted())
}

// RequestAXTrustPrompt triggers the native macOS Accessibility permission prompt.
func RequestAXTrustPrompt() bool {
	return bool(C.wb_ax_request_trust_prompt())
}

// ScreenCapturePreflight returns whether the current process has macOS Screen Recording permission.
func ScreenCapturePreflight() bool {
	return bool(C.wb_screen_capture_preflight())
}

// FrontmostPID returns the PID of the current frontmost macOS application.
func FrontmostPID() int {
	return int(C.wb_frontmost_pid())
}

// ActivatePID brings the specified PID to the foreground.
func ActivatePID(pid int) bool {
	return bool(C.wb_activate_pid(C.int(pid)))
}

// OpenBundleID launches or activates an application by Bundle ID.
func OpenBundleID(bundleID string) error {
	cStr := C.CString(bundleID)
	defer C.free(unsafe.Pointer(cStr))
	if !bool(C.wb_open_bundle_id(cStr)) {
		return fmt.Errorf("无法打开应用: %s", bundleID)
	}
	return nil
}

// ResolveAppBundleID resolves a macOS display name or bundle ID to a canonical Bundle ID.
func ResolveAppBundleID(nameOrBundleID string) string {
	trimmed := strings.TrimSpace(nameOrBundleID)
	if trimmed == "" {
		return ""
	}
	cStr := C.CString(trimmed)
	defer C.free(unsafe.Pointer(cStr))
	cRes := C.wb_resolve_app_bundle_id(cStr)
	if cRes == nil {
		return trimmed
	}
	defer C.free(unsafe.Pointer(cRes))
	return C.GoString(cRes)
}

// ClipboardGetText reads plain text from the macOS system pasteboard.
func ClipboardGetText() (string, bool) {
	cStr := C.wb_clipboard_get_text()
	if cStr == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(cStr))
	return C.GoString(cStr), true
}

// ClipboardSetText writes UTF-8 plain text to the macOS system pasteboard.
func ClipboardSetText(text string) error {
	cStr := C.CString(text)
	defer C.free(unsafe.Pointer(cStr))
	if !bool(C.wb_clipboard_set_text(cStr)) {
		return errors.New("写入系统剪贴板失败")
	}
	return nil
}

// ListRunningApps returns all running GUI applications.
func ListRunningApps() ([]AppInfo, error) {
	cJSON := C.wb_list_running_apps_json()
	if cJSON == nil {
		return nil, errors.New("获取运行应用列表失败")
	}
	defer C.free(unsafe.Pointer(cJSON))
	var apps []AppInfo
	if err := json.Unmarshal([]byte(C.GoString(cJSON)), &apps); err != nil {
		return nil, err
	}
	return apps, nil
}

// ListWindows returns on-screen windows, optionally filtered by targetPID (>0).
func ListWindows(targetPID int) ([]WindowInfo, error) {
	cJSON := C.wb_list_windows_json(C.int(targetPID))
	if cJSON == nil {
		return nil, errors.New("获取窗口列表失败")
	}
	defer C.free(unsafe.Pointer(cJSON))
	var wins []WindowInfo
	if err := json.Unmarshal([]byte(C.GoString(cJSON)), &wins); err != nil {
		return nil, err
	}
	return wins, nil
}

// WindowExists checks whether a CGWindowID is still valid and returns its owning PID.
func WindowExists(windowID uint32) (bool, int) {
	var pid C.int
	ok := bool(C.wb_window_exists(C.uint32_t(windowID), &pid))
	return ok, int(pid)
}

// IsPointOccluded checks whether another on-screen window covers (screenX, screenY) above windowID.
func IsPointOccluded(windowID uint32, screenX, screenY float64) bool {
	return bool(C.wb_is_point_occluded(C.uint32_t(windowID), C.double(screenX), C.double(screenY)))
}

// InspectWindow inspects the Accessibility tree of (pid, windowID).
func InspectWindow(pid int, windowID uint32, maxElements int) (*InspectResult, error) {
	cJSON := C.wb_inspect_window_ax_json(C.int(pid), C.uint32_t(windowID), C.int(maxElements))
	if cJSON == nil {
		return nil, errors.New("读取窗口辅助功能树失败")
	}
	defer C.free(unsafe.Pointer(cJSON))
	raw := C.GoString(cJSON)
	var res InspectResult
	var wire struct {
		*InspectResult
		Error    string `json:"error"`
		Elements []struct {
			ElementInfo
			Path []int `json:"path"`
		} `json:"elements"`
	}
	wire.InspectResult = &res
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, err
	}
	if wire.Error != "" {
		return nil, errors.New(wire.Error)
	}
	res.Elements = make([]ElementInfo, len(wire.Elements))
	for i, element := range wire.Elements {
		res.Elements[i] = element.ElementInfo
		res.Elements[i].Path = element.Path
	}
	return &res, nil
}

// AXPress performs AXPress/AXConfirm on the element identified by path.
func AXPress(pid int, windowID uint32, path []int) error {
	if len(path) == 0 {
		return errors.New("无效控件路径")
	}
	cPath := make([]C.int, len(path))
	for i, p := range path {
		cPath[i] = C.int(p)
	}
	var errBuf [256]C.char
	ok := bool(C.wb_ax_press_path(C.int(pid), C.uint32_t(windowID), &cPath[0], C.int(len(cPath)), &errBuf[0], C.int(len(errBuf))))
	if !ok {
		return errors.New(C.GoString(&errBuf[0]))
	}
	return nil
}

// AXSetValue sets kAXValueAttribute on the element identified by path.
func AXSetValue(pid int, windowID uint32, path []int, value string) error {
	if len(path) == 0 {
		return errors.New("无效控件路径")
	}
	cPath := make([]C.int, len(path))
	for i, p := range path {
		cPath[i] = C.int(p)
	}
	cVal := C.CString(value)
	defer C.free(unsafe.Pointer(cVal))
	var errBuf [256]C.char
	ok := bool(C.wb_ax_set_value_path(C.int(pid), C.uint32_t(windowID), &cPath[0], C.int(len(cPath)), cVal, &errBuf[0], C.int(len(errBuf))))
	if !ok {
		return errors.New(C.GoString(&errBuf[0]))
	}
	return nil
}

// AXFocus sets kAXFocusedAttribute=true on the element identified by path.
func AXFocus(pid int, windowID uint32, path []int) error {
	if len(path) == 0 {
		return errors.New("无效控件路径")
	}
	cPath := make([]C.int, len(path))
	for i, p := range path {
		cPath[i] = C.int(p)
	}
	var errBuf [256]C.char
	ok := bool(C.wb_ax_focus_path(C.int(pid), C.uint32_t(windowID), &cPath[0], C.int(len(cPath)), &errBuf[0], C.int(len(errBuf))))
	if !ok {
		return errors.New(C.GoString(&errBuf[0]))
	}
	return nil
}

// AXClickMenu clicks a menu bar item path such as ["File", "Save"].
func AXClickMenu(pid int, items []string) error {
	if len(items) == 0 {
		return errors.New("菜单路径不能为空")
	}
	cItems := make([]*C.char, len(items))
	for i, it := range items {
		cItems[i] = C.CString(it)
		defer C.free(unsafe.Pointer(cItems[i]))
	}
	var errBuf [256]C.char
	ok := bool(C.wb_ax_click_menu_path(C.int(pid), &cItems[0], C.int(len(cItems)), &errBuf[0], C.int(len(errBuf))))
	if !ok {
		return errors.New(C.GoString(&errBuf[0]))
	}
	return nil
}

// CGGetCursorPos returns the current screen cursor position.
func CGGetCursorPos() (float64, float64, bool) {
	var x, y C.double
	ok := bool(C.wb_cg_get_cursor_pos(&x, &y))
	return float64(x), float64(y), ok
}

// CGWarpCursor silently restores the cursor position without firing hover/move events.
func CGWarpCursor(screenX, screenY float64) bool {
	return bool(C.wb_cg_warp_cursor(C.double(screenX), C.double(screenY)))
}

// CGHover moves the mouse cursor to screen point coordinates (screenX, screenY) firing hover events.
func CGHover(screenX, screenY float64) error {
	if !bool(C.wb_cg_hover(C.double(screenX), C.double(screenY))) {
		return errors.New("CoreGraphics 悬停事件发送失败")
	}
	return nil
}

// CGClick clicks at screen point coordinates (screenX, screenY).
func CGClick(screenX, screenY float64) error {
	if !bool(C.wb_cg_click(C.double(screenX), C.double(screenY))) {
		return errors.New("CoreGraphics 点击事件发送失败")
	}
	return nil
}

// CGDoubleClick double-clicks at screen point coordinates (screenX, screenY).
func CGDoubleClick(screenX, screenY float64) error {
	if !bool(C.wb_cg_double_click(C.double(screenX), C.double(screenY))) {
		return errors.New("CoreGraphics 双击事件发送失败")
	}
	return nil
}

// CGRightClick right-clicks at screen point coordinates (screenX, screenY).
func CGRightClick(screenX, screenY float64) error {
	if !bool(C.wb_cg_right_click(C.double(screenX), C.double(screenY))) {
		return errors.New("CoreGraphics 右键点击事件发送失败")
	}
	return nil
}

// CGDrag drags with the left mouse button from (fromX, fromY) to (toX, toY).
func CGDrag(fromX, fromY, toX, toY float64) error {
	if !bool(C.wb_cg_drag(C.double(fromX), C.double(fromY), C.double(toX), C.double(toY))) {
		return errors.New("CoreGraphics 拖拽事件发送失败")
	}
	return nil
}

// CGTypeUnicode types arbitrary UTF-8 (including Chinese/Unicode) via CoreGraphics UTF-16 events.
func CGTypeUnicode(text string) error {
	if text == "" {
		return nil
	}
	u16 := utf16.Encode([]rune(text))
	if len(u16) == 0 {
		return nil
	}
	if !bool(C.wb_cg_type_unicode((*C.uint16_t)(unsafe.Pointer(&u16[0])), C.int(len(u16)))) {
		return errors.New("CoreGraphics Unicode 输入失败")
	}
	return nil
}

// CGScroll scrolls at (screenX, screenY) in the given direction.
func CGScroll(screenX, screenY float64, direction string) error {
	var dx, dy int32
	switch direction {
	case "up":
		dy = 5
	case "down":
		dy = -5
	case "left":
		dx = 5
	case "right":
		dx = -5
	default:
		return fmt.Errorf("不支持的滚动方向: %s", direction)
	}
	if !bool(C.wb_cg_scroll(C.double(screenX), C.double(screenY), C.int32_t(dy), C.int32_t(dx))) {
		return errors.New("CoreGraphics 滚动事件发送失败")
	}
	return nil
}

// CGPressKey presses a key combo such as "return", "cmd+c", "cmd+shift+s", "escape".
func CGPressKey(combo string) error {
	return CGPressKeyForPID(0, combo)
}

// CGPressKeyForPID posts a key combo directly to a target PID (or HID tap if pid <= 0).
func CGPressKeyForPID(pid int, combo string) error {
	keycode, flags, err := parseKeyCombo(combo)
	if err != nil {
		return err
	}
	if !bool(C.wb_cg_press_key_pid(C.int(pid), C.uint16_t(keycode), C.uint64_t(flags))) {
		return fmt.Errorf("发送按键 %q 失败", combo)
	}
	return nil
}

// CaptureWindowPNG captures a single window screenshot via ScreenCaptureKit.
func CaptureWindowPNG(windowID uint32) (*ScreenshotResult, error) {
	var pngPtr *C.uint8_t
	var pngLen, pxW, pxH C.int
	var scale C.double
	var errBuf [256]C.char
	ok := bool(C.wb_capture_window_png(C.uint32_t(windowID), &pngPtr, &pngLen, &pxW, &pxH, &scale, &errBuf[0], C.int(len(errBuf))))
	if !ok {
		return nil, errors.New(C.GoString(&errBuf[0]))
	}
	defer C.free(unsafe.Pointer(pngPtr))
	data := C.GoBytes(unsafe.Pointer(pngPtr), pngLen)
	return &ScreenshotResult{
		PNG:         data,
		PixelWidth:  int(pxW),
		PixelHeight: int(pxH),
		ScaleFactor: float64(scale),
	}, nil
}

// IsEscapeKeyPressed returns true if the physical Escape key is currently held down.
func IsEscapeKeyPressed() bool {
	return bool(C.wb_cg_is_escape_pressed())
}

// RecognizeTextInPNG runs macOS Vision.framework OCR on a window PNG and returns virtual OCRText elements.
func RecognizeTextInPNG(pngData []byte, winBounds Bounds) ([]ElementInfo, error) {
	if len(pngData) == 0 || winBounds.Width <= 0 || winBounds.Height <= 0 {
		return nil, nil
	}
	cJSON := C.wb_vision_ocr_png_json(
		(*C.uint8_t)(unsafe.Pointer(&pngData[0])),
		C.int(len(pngData)),
		C.double(winBounds.X),
		C.double(winBounds.Y),
		C.double(winBounds.Width),
		C.double(winBounds.Height),
	)
	if cJSON == nil {
		return nil, errors.New("Vision OCR 执行失败")
	}
	defer C.free(unsafe.Pointer(cJSON))
	var elems []ElementInfo
	if err := json.Unmarshal([]byte(C.GoString(cJSON)), &elems); err != nil {
		return nil, err
	}
	return elems, nil
}

// RunAppLoop runs the macOS Cocoa NSApplication main event loop until ctx is canceled.
func RunAppLoop(ctx context.Context) {
	go func() {
		<-ctx.Done()
		C.wb_app_stop_loop()
	}()
	C.wb_app_run_loop()
}

// ShowControlHUD displays or updates the non-activating, screenshot-excluded AI control pill.
func ShowControlHUD(status string) {
	cStr := C.CString(status)
	defer C.free(unsafe.Pointer(cStr))
	C.wb_hud_show(cStr)
}

// HideControlHUD hides the floating AI control pill.
func HideControlHUD() {
	C.wb_hud_hide()
}

// FlashControlPoint briefly flashes a click-through ring at the target screen coordinate.
func FlashControlPoint(screenX, screenY float64) {
	C.wb_hud_flash_point(C.double(screenX), C.double(screenY))
}

const (
	flagShift   uint64 = 1 << 17 // kCGEventFlagMaskShift
	flagControl uint64 = 1 << 18 // kCGEventFlagMaskControl
	flagOption  uint64 = 1 << 19 // kCGEventFlagMaskAlternate
	flagCommand uint64 = 1 << 20 // kCGEventFlagMaskCommand
)

var macKeyCodes = map[string]uint16{
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
	"c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10,
	"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18,
	"9": 0x19, "7": 0x1A, "-": 0x1B, "8": 0x1C, "0": 0x1D, "]": 0x1E, "o": 0x1F, "u": 0x20,
	"[": 0x21, "i": 0x22, "p": 0x23, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28, ";": 0x29,
	"\\": 0x2A, ",": 0x2B, "/": 0x2C, "n": 0x2D, "m": 0x2E, ".": 0x2F, "`": 0x32,
	"return": 0x24, "enter": 0x24, "tab": 0x30, "space": 0x31, "delete": 0x33, "backspace": 0x33,
	"escape": 0x35, "esc": 0x35,
	"f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61,
	"f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D, "f11": 0x67, "f12": 0x6F,
	"left": 0x7B, "right": 0x7C, "down": 0x7D, "up": 0x7E,
	"home": 0x73, "end": 0x77, "pageup": 0x74, "pagedown": 0x79,
}

func parseKeyCombo(combo string) (uint16, uint64, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(combo)), "+")
	if len(parts) == 0 || parts[0] == "" {
		return 0, 0, errors.New("按键不能为空")
	}
	var flags uint64
	for i := 0; i < len(parts)-1; i++ {
		switch strings.TrimSpace(parts[i]) {
		case "cmd", "command", "super", "meta":
			flags |= flagCommand
		case "ctrl", "control":
			flags |= flagControl
		case "alt", "opt", "option":
			flags |= flagOption
		case "shift":
			flags |= flagShift
		default:
			return 0, 0, fmt.Errorf("未知修饰键: %s", parts[i])
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	code, ok := macKeyCodes[key]
	if !ok {
		return 0, 0, fmt.Errorf("未知按键: %s", key)
	}
	return code, flags, nil
}
