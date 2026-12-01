package tools

import (
	"fmt"

	"tether/internal/desktop"
)

// resolveWindowPoint converts a coordinate in "window" (points, default),
// "screenshot" (pixels divided by scaleFactor), or "normalized" (0–1000 Gemini grid)
// into window-local points and validates that it falls inside the window bounds.
func resolveWindowPoint(x, y float64, coordSpace string, bounds desktop.Bounds, scaleFactor float64) (float64, float64, error) {
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return 0, 0, fmt.Errorf("窗口尺寸无效 (%.0fx%.0f)", bounds.Width, bounds.Height)
	}
	var lx, ly float64
	switch coordSpace {
	case "", "window":
		lx, ly = x, y
	case "screenshot":
		if scaleFactor > 0 {
			lx = x / scaleFactor
			ly = y / scaleFactor
		} else {
			lx, ly = x, y
		}
	case "normalized":
		if x < 0 || x > 1000 || y < 0 || y > 1000 {
			return 0, 0, fmt.Errorf("归一化坐标 (%.1f, %.1f) 超出 0–1000 范围", x, y)
		}
		lx = (x / 1000.0) * bounds.Width
		ly = (y / 1000.0) * bounds.Height
	default:
		return 0, 0, fmt.Errorf("不支持的 coordSpace: %s（支持 window/screenshot/normalized）", coordSpace)
	}
	if lx < 0 || ly < 0 || lx > bounds.Width || ly > bounds.Height {
		return 0, 0, fmt.Errorf("点击坐标 (%.1f, %.1f) 超出目标窗口范围 (%.0fx%.0f)", lx, ly, bounds.Width, bounds.Height)
	}
	return lx, ly, nil
}
