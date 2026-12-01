//go:build !darwin

package desktop

import (
	"context"
	"errors"
	"fmt"
	"runtime"
)

func unsupported() error {
	return fmt.Errorf("原生桌面驱动当前仅支持 macOS（当前平台：%s/%s）", runtime.GOOS, runtime.GOARCH)
}

func AXIsTrusted() bool                                            { return false }
func RequestAXTrustPrompt() bool                                   { return false }
func ScreenCapturePreflight() bool                                 { return false }
func FrontmostPID() int                                            { return 0 }
func ActivatePID(_ int) bool                                       { return false }
func OpenBundleID(_ string) error                                  { return unsupported() }
func ResolveAppBundleID(nameOrBundleID string) string              { return nameOrBundleID }
func ClipboardGetText() (string, bool)                             { return "", false }
func ClipboardSetText(_ string) error                              { return unsupported() }
func ListRunningApps() ([]AppInfo, error)                          { return nil, unsupported() }
func ListWindows(_ int) ([]WindowInfo, error)                      { return nil, unsupported() }
func WindowExists(_ uint32) (bool, int)                            { return false, 0 }
func IsPointOccluded(_ uint32, _, _ float64) bool                  { return false }
func InspectWindow(_ int, _ uint32, _ int) (*InspectResult, error) { return nil, unsupported() }
func AXPress(_ int, _ uint32, _ []int) error                       { return unsupported() }
func AXSetValue(_ int, _ uint32, _ []int, _ string) error          { return unsupported() }
func AXFocus(_ int, _ uint32, _ []int) error                       { return unsupported() }
func AXClickMenu(_ int, _ []string) error                          { return unsupported() }
func CGGetCursorPos() (float64, float64, bool)                     { return 0, 0, false }
func CGWarpCursor(_, _ float64) bool                               { return false }
func CGHover(_, _ float64) error                                   { return unsupported() }
func CGClick(_, _ float64) error                                   { return unsupported() }
func CGDoubleClick(_, _ float64) error                             { return unsupported() }
func CGRightClick(_, _ float64) error                              { return unsupported() }
func CGDrag(_, _, _, _ float64) error                              { return unsupported() }
func CGTypeUnicode(_ string) error                                 { return unsupported() }
func CGScroll(_, _ float64, _ string) error                        { return unsupported() }
func CGPressKey(_ string) error                                    { return unsupported() }
func CGPressKeyForPID(_ int, _ string) error                       { return unsupported() }
func CaptureWindowPNG(_ uint32) (*ScreenshotResult, error)         { return nil, errors.New(unsupported().Error()) }
func IsEscapeKeyPressed() bool                                     { return false }
func RecognizeTextInPNG(_ []byte, _ Bounds) ([]ElementInfo, error) { return nil, nil }
func RunAppLoop(ctx context.Context)                               { <-ctx.Done() }
func ShowControlHUD(_ string)                                      {}
func HideControlHUD()                                              {}
func FlashControlPoint(_, _ float64)                               {}
