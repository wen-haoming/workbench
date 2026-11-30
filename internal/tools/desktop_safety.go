package tools

import (
	"bytes"
	"image/png"
	"math"
	"strings"
)

var riskyActionKeywords = []string{
	"确认支付", "立即支付", "去支付", "付款", "转账", "确认转账", "立即付款",
	"永久删除", "彻底删除", "清空废纸篓", "格式化", "恢复出厂",
	"pay now", "confirm payment", "send money", "wire transfer",
	"delete permanently", "permanently delete", "empty trash", "erase disk", "factory reset",
}

// checkRiskyDesktopTarget returns true and the matched keyword if targetLabel looks like
// an irreversible financial or destructive action that requires explicit confirmRisky=true.
func checkRiskyDesktopTarget(targetLabel string) (bool, string) {
	lower := strings.ToLower(strings.TrimSpace(targetLabel))
	if lower == "" {
		return false, ""
	}
	for _, kw := range riskyActionKeywords {
		if strings.Contains(lower, kw) {
			return true, kw
		}
	}
	return false, ""
}

// isUserCursorTakeover returns true if the actual cursor jumped far (>180pt) from the
// last automation cursor position, indicating the user physically seized the mouse to stop automation.
func isUserCursorTakeover(expectedX, expectedY, actualX, actualY float64) bool {
	dx := actualX - expectedX
	dy := actualY - expectedY
	return math.Hypot(dx, dy) > 180.0
}

// pngVisualChanged compares two PNG screenshots using a lightweight 16x16 luminance grid
// so desktop_action can confirm visual updates on Canvas/Electron UIs even when the AX tree is static.
func pngVisualChanged(beforePNG, afterPNG []byte) bool {
	if len(beforePNG) == 0 || len(afterPNG) == 0 {
		return false
	}
	if bytes.Equal(beforePNG, afterPNG) {
		return false
	}
	imgA, errA := png.Decode(bytes.NewReader(beforePNG))
	imgB, errB := png.Decode(bytes.NewReader(afterPNG))
	if errA != nil || errB != nil {
		return !bytes.Equal(beforePNG, afterPNG)
	}
	bA, bB := imgA.Bounds(), imgB.Bounds()
	if bA.Dx() != bB.Dx() || bA.Dy() != bB.Dy() || bA.Dx() == 0 || bA.Dy() == 0 {
		return true
	}

	const grid = 16
	var totalDiff float64
	samples := 0
	for gy := 0; gy < grid; gy++ {
		y := bA.Min.Y + (gy*bA.Dy())/grid
		for gx := 0; gx < grid; gx++ {
			x := bA.Min.X + (gx*bA.Dx())/grid
			r1, g1, bl1, _ := imgA.At(x, y).RGBA()
			r2, g2, bl2, _ := imgB.At(x, y).RGBA()
			lum1 := float64(r1>>8)*0.299 + float64(g1>>8)*0.587 + float64(bl1>>8)*0.114
			lum2 := float64(r2>>8)*0.299 + float64(g2>>8)*0.587 + float64(bl2>>8)*0.114
			totalDiff += math.Abs(lum1 - lum2)
			samples++
		}
	}
	if samples == 0 {
		return false
	}
	return (totalDiff / float64(samples)) > 1.5
}
