package tools

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"tether/internal/config"
)

func TestCheckRiskyDesktopTarget(t *testing.T) {
	riskyCases := []string{
		"确认支付",
		"立即支付 ¥99",
		"永久删除文件",
		"清空废纸篓",
		"Pay Now",
		"Delete Permanently",
		"Confirm Payment",
	}
	for _, tc := range riskyCases {
		if risky, kw := checkRiskyDesktopTarget(tc); !risky || kw == "" {
			t.Errorf("expected %q to be flagged as risky", tc)
		}
	}

	safeCases := []string{"保存", "编译", "刷新", "OK", "Cancel", "Run Tests", ""}
	for _, tc := range safeCases {
		if risky, kw := checkRiskyDesktopTarget(tc); risky {
			t.Errorf("expected %q to be safe, got keyword %q", tc, kw)
		}
	}
}

func TestIsUserCursorTakeover(t *testing.T) {
	if isUserCursorTakeover(100, 100, 120, 110) {
		t.Fatal("small cursor drift should not trigger takeover")
	}
	if !isUserCursorTakeover(100, 100, 350, 100) {
		t.Fatal("large cursor jump (>180pt) should trigger takeover emergency stop")
	}
}

func TestPNGVisualChanged(t *testing.T) {
	makeSolidPNG := func(c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.Bytes()
	}

	white := makeSolidPNG(color.RGBA{255, 255, 255, 255})
	black := makeSolidPNG(color.RGBA{10, 10, 10, 255})

	if pngVisualChanged(white, white) {
		t.Fatal("identical PNGs should report no visual change")
	}
	if !pngVisualChanged(white, black) {
		t.Fatal("white vs black PNG should report visual change")
	}
}

func TestDefaultRuntimeDirUsesWorkbench(t *testing.T) {
	dir := config.DefaultRuntimeDir()
	if !strings.HasSuffix(filepath.Clean(dir), "workbench") {
		t.Fatalf("expected DefaultRuntimeDir to end with workbench, got %q", dir)
	}
}
