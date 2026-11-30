package desktop

// Bounds represents a rectangle in screen points (plus optional window-local offset).
type Bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	LocalX float64 `json:"localX,omitempty"`
	LocalY float64 `json:"localY,omitempty"`
}

// AppInfo describes a running GUI application.
type AppInfo struct {
	BundleID string `json:"bundleId"`
	Name     string `json:"name"`
	PID      int    `json:"pid"`
	Active   bool   `json:"active"`
	Hidden   bool   `json:"hidden"`
	Regular  bool   `json:"regular"`
}

// WindowInfo describes an on-screen application window.
type WindowInfo struct {
	WindowID    uint32  `json:"windowId"`
	PID         int     `json:"pid"`
	BundleID    string  `json:"bundleId"`
	Owner       string  `json:"owner"`
	Title       string  `json:"title"`
	Focused     bool    `json:"focused"`
	ScaleFactor float64 `json:"scaleFactor"`
	Bounds      Bounds  `json:"bounds"`
}

// ElementInfo describes a single Accessibility UI element.
type ElementInfo struct {
	ID      string   `json:"id"`
	Role    string   `json:"role"`
	Name    string   `json:"name,omitempty"`
	Value   string   `json:"value,omitempty"`
	Enabled bool     `json:"enabled"`
	Focused bool     `json:"focused,omitempty"`
	Actions []string `json:"actions,omitempty"`
	Bounds  *Bounds  `json:"bounds,omitempty"`
	Path    []int    `json:"-"`
}

// InspectResult is returned by InspectWindow.
type InspectResult struct {
	PID         int           `json:"pid"`
	WindowID    uint32        `json:"windowId"`
	Title       string        `json:"title"`
	Bounds      Bounds        `json:"bounds"`
	ScaleFactor float64       `json:"scaleFactor"`
	Elements    []ElementInfo `json:"elements"`
	Windows     []WindowInfo  `json:"windows,omitempty"`
}

// ScreenshotResult contains a captured target window PNG and coordinate metadata.
type ScreenshotResult struct {
	PNG         []byte  `json:"-"`
	PixelWidth  int     `json:"pixelWidth"`
	PixelHeight int     `json:"pixelHeight"`
	ScaleFactor float64 `json:"scaleFactor"`
}
