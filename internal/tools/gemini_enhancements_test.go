package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tether/internal/audit"
	"tether/internal/config"
	"tether/internal/desktop"
	"tether/internal/mcp"
)

func TestResolveWindowPointNormalizedAndBounds(t *testing.T) {
	bounds := desktop.Bounds{X: 100, Y: 50, Width: 1200, Height: 800}

	// Normalized center (500, 500) -> (600, 400)
	lx, ly, err := resolveWindowPoint(500, 500, "normalized", bounds, 2.0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if math.Abs(lx-600) > 1e-6 || math.Abs(ly-400) > 1e-6 {
		t.Fatalf("got (%.2f, %.2f), want (600, 400)", lx, ly)
	}

	// Normalized edges (0, 1000) -> (0, 800)
	lx, ly, err = resolveWindowPoint(0, 1000, "normalized", bounds, 2.0)
	if err != nil || lx != 0 || ly != 800 {
		t.Fatalf("got (%.2f, %.2f, %v), want (0, 800, nil)", lx, ly, err)
	}

	// Out of range normalized (> 1000) must fail
	if _, _, err := resolveWindowPoint(1001, 500, "normalized", bounds, 2.0); err == nil {
		t.Fatalf("expected out-of-range error for normalized x=1001")
	}

	// Screenshot pixel space with scaleFactor=2.0: (400, 300) -> (200, 150)
	lx, ly, err = resolveWindowPoint(400, 300, "screenshot", bounds, 2.0)
	if err != nil || lx != 200 || ly != 150 {
		t.Fatalf("got (%.2f, %.2f, %v), want (200, 150, nil)", lx, ly, err)
	}

	// Default window space
	lx, ly, err = resolveWindowPoint(120, 80, "", bounds, 2.0)
	if err != nil || lx != 120 || ly != 80 {
		t.Fatalf("got (%.2f, %.2f, %v), want (120, 80, nil)", lx, ly, err)
	}

	// Unsupported coordSpace
	if _, _, err := resolveWindowPoint(10, 10, "screen", bounds, 2.0); err == nil {
		t.Fatalf("expected error for unsupported coordSpace")
	}
}

func makeSyntheticPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / max(1, w)),
				G: uint8((y * 255) / max(1, h)),
				B: uint8(((x + y) * 127) / max(1, w+h)),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestCompressScreenshotForMCP(t *testing.T) {
	// 3000x2000 Retina PNG -> should downscale to 1536x1024 JPEG by default
	rawPNG := makeSyntheticPNG(t, 3000, 2000)
	comp := compressScreenshotForMCP(rawPNG, 2.0, 0)
	if comp.MimeType != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %s", comp.MimeType)
	}
	if comp.PixelWidth != 1536 || comp.PixelHeight != 1024 {
		t.Fatalf("expected 1536x1024, got %dx%d", comp.PixelWidth, comp.PixelHeight)
	}
	if comp.OriginalPixelWidth != 3000 || comp.OriginalPixelHeight != 2000 {
		t.Fatalf("unexpected original dimensions: %dx%d", comp.OriginalPixelWidth, comp.OriginalPixelHeight)
	}
	wantScale := 2.0 * (1536.0 / 3000.0)
	if math.Abs(comp.ScaleFactor-wantScale) > 1e-4 {
		t.Fatalf("got scaleFactor=%.4f, want %.4f", comp.ScaleFactor, wantScale)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(comp.Data))
	if err != nil {
		t.Fatalf("compressed bytes not valid JPEG: %v", err)
	}
	if decoded.Bounds().Dx() != 1536 || decoded.Bounds().Dy() != 1024 {
		t.Fatalf("decoded JPEG dimensions mismatch: %v", decoded.Bounds())
	}

	// Custom imageMaxEdge=1024
	compSmall := compressScreenshotForMCP(rawPNG, 2.0, 1024)
	if compSmall.PixelWidth != 1024 || compSmall.PixelHeight != 683 {
		t.Fatalf("expected 1024x683, got %dx%d", compSmall.PixelWidth, compSmall.PixelHeight)
	}

	// Small image (640x480) must NOT be upscaled
	smallPNG := makeSyntheticPNG(t, 640, 480)
	compKeep := compressScreenshotForMCP(smallPNG, 2.0, 1536)
	if compKeep.PixelWidth != 640 || compKeep.PixelHeight != 480 || compKeep.ScaleFactor != 2.0 {
		t.Fatalf("small image unexpectedly resized: %+v", compKeep)
	}
}

func TestParseDesktopStepHoverDragAndNormalized(t *testing.T) {
	// Hover with normalized coords
	step, err := parseDesktopStep("desktop_action", map[string]any{
		"action":     "hover",
		"x":          500.0,
		"y":          250.0,
		"coordSpace": "normalized",
	})
	if err != nil {
		t.Fatalf("hover step failed: %v", err)
	}
	if step.Action != "hover" || step.CoordSpace != "normalized" {
		t.Fatalf("unexpected step: %+v", step)
	}

	// Drag with normalized coords
	step, err = parseDesktopStep("desktop_action", map[string]any{
		"action":     "drag",
		"x":          100.0,
		"y":          200.0,
		"toX":        800.0,
		"toY":        600.0,
		"coordSpace": "normalized",
	})
	if err != nil {
		t.Fatalf("drag step failed: %v", err)
	}
	if step.ToX == nil || *step.ToX != 800 || step.ToY == nil || *step.ToY != 600 {
		t.Fatalf("unexpected drag targets: %+v", step)
	}

	// Drag without toX/toY must fail
	if _, err := parseDesktopStep("desktop_action", map[string]any{
		"action": "drag",
		"x":      100.0,
		"y":      200.0,
	}); err == nil {
		t.Fatalf("expected error when drag omits toX/toY")
	}

	// Invalid coordSpace must fail
	if _, err := parseDesktopStep("desktop_action", map[string]any{
		"action":     "click",
		"x":          100.0,
		"y":          200.0,
		"coordSpace": "invalid",
	}); err == nil {
		t.Fatalf("expected error for invalid coordSpace")
	}
}

func TestDomainToolsRegistrationAndAnnotations(t *testing.T) {
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sampleFile := filepath.Join(workDir, "sample.txt")
	if err := os.WriteFile(sampleFile, []byte("hello domain tools"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgData, _ := json.Marshal(map[string]any{
		"allowedDirectories":  []string{workDir},
		"writableDirectories": []string{workDir},
		"logFile":             filepath.Join(tmp, "audit.jsonl"),
	})
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, cfgData, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	logger, err := audit.New(cfg.LogFile)
	if err != nil {
		t.Fatal(err)
	}

	d := NewDispatcher(cfg, logger)
	defs := d.DomainToolDefinitions()
	if len(defs) != 9 {
		t.Fatalf("expected 9 domain tools, got %d", len(defs))
	}

	roByName := map[string]bool{}
	for _, def := range defs {
		if def.Annotations != nil && def.Annotations.ReadOnlyHint != nil {
			roByName[def.Name] = *def.Annotations.ReadOnlyHint
		}
	}
	if !roByName["files_read"] || !roByName["desktop_read"] {
		t.Fatalf("expected files_read and desktop_read to have ReadOnlyHint=true, got %+v", roByName)
	}
	if roByName["files_write"] || roByName["desktop_act"] {
		t.Fatalf("expected files_write and desktop_act to have ReadOnlyHint=false, got %+v", roByName)
	}

	srv := mcp.NewServer("Workbench", "test")
	d.RegisterDomainTools(srv)

	// Valid read via files_read + cross-domain rejection (write_allowed_file on files_read)
	req1, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "files_read",
			"arguments": map[string]any{"operation": "read_allowed_file", "filePath": sampleFile},
		},
	})
	req2, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{
			"name":      "files_read",
			"arguments": map[string]any{"operation": "write_allowed_file", "filePath": sampleFile, "text": "x"},
		},
	})

	var out bytes.Buffer
	input := string(req1) + "\n" + string(req2) + "\n"
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	outStr := out.String()
	if !strings.Contains(outStr, "hello domain tools") {
		t.Fatalf("expected files_read response to contain file content, got: %s", outStr)
	}
	if !strings.Contains(outStr, "不支持操作 write_allowed_file") {
		t.Fatalf("expected cross-domain rejection error, got: %s", outStr)
	}
}
