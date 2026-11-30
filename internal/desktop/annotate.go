package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"
)

// 5x7 minimal pixel bitmap font for digits 0-9 (zero external font dependencies).
var digitFont5x7 = map[rune][7]uint8{
	'0': {0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	'1': {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'2': {0b01110, 0b10001, 0b00001, 0b00110, 0b01000, 0b10000, 0b11111},
	'3': {0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	'4': {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5': {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	'6': {0b01110, 0b10000, 0b11110, 0b10001, 0b10001, 0b10001, 0b01110},
	'7': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8': {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9': {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00001, 0b01110},
}

// AnnotateScreenshotPNG overlays Set-of-Mark bounding boxes and numeric element IDs
// (matching elem_N) onto a window PNG screenshot so multimodal models like Gemini can
// visually ground interactive targets in one shot.
func AnnotateScreenshotPNG(pngBytes []byte, elements []ElementInfo, scale float64) ([]byte, error) {
	if len(pngBytes) == 0 || len(elements) == 0 {
		return pngBytes, nil
	}
	if scale <= 0 {
		scale = 1.0
	}
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)

	boxColor := color.RGBA{R: 220, G: 38, B: 38, A: 230}
	badgeBg := color.RGBA{R: 220, G: 38, B: 38, A: 245}
	badgeFg := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	glyphScale := int(math.Max(1, math.Round(scale)))
	borderWidth := int(math.Max(1, math.Round(scale)))

	for _, el := range elements {
		if el.Bounds == nil || el.Bounds.Width <= 2 || el.Bounds.Height <= 2 {
			continue
		}
		numStr := strings.TrimPrefix(el.ID, "elem_")
		if _, err := strconv.Atoi(numStr); err != nil {
			continue
		}

		x0 := int(math.Round(el.Bounds.LocalX * scale))
		y0 := int(math.Round(el.Bounds.LocalY * scale))
		x1 := int(math.Round((el.Bounds.LocalX + el.Bounds.Width) * scale))
		y1 := int(math.Round((el.Bounds.LocalY + el.Bounds.Height) * scale))

		if x1 <= b.Min.X || y1 <= b.Min.Y || x0 >= b.Max.X || y0 >= b.Max.Y {
			continue
		}
		x0 = clampInt(x0, b.Min.X, b.Max.X-1)
		y0 = clampInt(y0, b.Min.Y, b.Max.Y-1)
		x1 = clampInt(x1, b.Min.X, b.Max.X-1)
		y1 = clampInt(y1, b.Min.Y, b.Max.Y-1)
		if x1-x0 < 3 || y1-y0 < 3 {
			continue
		}

		drawRectOutline(dst, x0, y0, x1, y1, borderWidth, boxColor)
		drawBadge(dst, x0, y0, numStr, glyphScale, badgeBg, badgeFg)
	}

	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func drawRectOutline(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	b := img.Bounds()
	for t := 0; t < thickness; t++ {
		for x := x0; x <= x1; x++ {
			setPixelSafe(img, b, x, y0+t, c)
			setPixelSafe(img, b, x, y1-t, c)
		}
		for y := y0; y <= y1; y++ {
			setPixelSafe(img, b, x0+t, y, c)
			setPixelSafe(img, b, x1-t, y, c)
		}
	}
}

func drawBadge(img *image.RGBA, x0, y0 int, digits string, scale int, bg, fg color.RGBA) {
	b := img.Bounds()
	pad := 2 * scale
	charW := 5 * scale
	charH := 7 * scale
	gap := 1 * scale
	badgeW := pad*2 + len(digits)*charW + (len(digits)-1)*gap
	badgeH := pad*2 + charH

	bx := x0
	by := y0 - badgeH
	if by < b.Min.Y {
		by = y0
	}
	if bx+badgeW > b.Max.X {
		bx = b.Max.X - badgeW
	}
	if bx < b.Min.X {
		bx = b.Min.X
	}

	for y := by; y < by+badgeH; y++ {
		for x := bx; x < bx+badgeW; x++ {
			setPixelSafe(img, b, x, y, bg)
		}
	}

	cx := bx + pad
	cy := by + pad
	for _, ch := range digits {
		rows, ok := digitFont5x7[ch]
		if ok {
			for r := 0; r < 7; r++ {
				for col := 0; col < 5; col++ {
					if (rows[r]>>(4-col))&1 == 1 {
						for sy := 0; sy < scale; sy++ {
							for sx := 0; sx < scale; sx++ {
								setPixelSafe(img, b, cx+col*scale+sx, cy+r*scale+sy, fg)
							}
						}
					}
				}
			}
		}
		cx += charW + gap
	}
}

func setPixelSafe(img *image.RGBA, b image.Rectangle, x, y int, c color.RGBA) {
	if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
		img.SetRGBA(x, y, c)
	}
}
