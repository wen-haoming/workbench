package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestAnnotateScreenshotPNGDrawsBoxesAndBadges(t *testing.T) {
	base := image.NewRGBA(image.Rect(0, 0, 200, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 200; x++ {
			base.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, base); err != nil {
		t.Fatal(err)
	}

	elems := []ElementInfo{
		{
			ID:   "elem_1",
			Role: "AXButton",
			Name: "Send",
			Bounds: &Bounds{
				LocalX: 20, LocalY: 30, Width: 60, Height: 24,
			},
		},
		{
			ID:   "elem_12",
			Role: "AXTextArea",
			Name: "Input",
			Bounds: &Bounds{
				LocalX: 10, LocalY: 70, Width: 150, Height: 36,
			},
		},
	}

	annotated, err := AnnotateScreenshotPNG(raw.Bytes(), elems, 1.0)
	if err != nil {
		t.Fatalf("AnnotateScreenshotPNG error: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(annotated))
	if err != nil {
		t.Fatalf("annotated bytes not valid PNG: %v", err)
	}
	if decoded.Bounds().Dx() != 200 || decoded.Bounds().Dy() != 120 {
		t.Fatalf("unexpected dimensions: %v", decoded.Bounds())
	}

	// Verify border pixel on elem_1 top edge is red
	r, g, b, _ := decoded.At(30, 30).RGBA()
	if r < 40000 || g > 20000 || b > 20000 {
		t.Fatalf("expected red Set-of-Mark border at (30,30), got rgba=(%d,%d,%d)", r, g, b)
	}
}
