package tools

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
)

const (
	defaultScreenshotMaxEdge     = 1536 // Aligns cleanly with 2x 768x768 Gemini vision tiles
	minScreenshotMaxEdge         = 256
	maxScreenshotMaxEdge         = 4096
	defaultScreenshotJPEGQuality = 80
)

type compressedScreenshot struct {
	Data                []byte
	MimeType            string
	PixelWidth          int
	PixelHeight         int
	OriginalPixelWidth  int
	OriginalPixelHeight int
	ScaleFactor         float64
}

// compressScreenshotForMCP resizes (when longest edge > maxEdge) and JPEG-encodes a PNG screenshot
// strictly right before returning to the MCP client, keeping original PNG intact for Vision OCR and visual diff.
func compressScreenshotForMCP(pngData []byte, origScale float64, maxEdge int) compressedScreenshot {
	if len(pngData) == 0 {
		return compressedScreenshot{MimeType: "image/png", ScaleFactor: origScale}
	}
	if maxEdge <= 0 {
		maxEdge = defaultScreenshotMaxEdge
	}
	if maxEdge < minScreenshotMaxEdge {
		maxEdge = minScreenshotMaxEdge
	}
	if maxEdge > maxScreenshotMaxEdge {
		maxEdge = maxScreenshotMaxEdge
	}

	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return compressedScreenshot{
			Data:        pngData,
			MimeType:    "image/png",
			ScaleFactor: origScale,
		}
	}

	sb := src.Bounds()
	origW, origH := sb.Dx(), sb.Dy()
	if origW <= 0 || origH <= 0 {
		return compressedScreenshot{
			Data:        pngData,
			MimeType:    "image/png",
			ScaleFactor: origScale,
		}
	}

	dst := src
	outW, outH := origW, origH
	ratio := 1.0
	longest := origW
	if origH > longest {
		longest = origH
	}
	if longest > maxEdge {
		ratio = float64(maxEdge) / float64(longest)
		outW = max(1, int(math.Round(float64(origW)*ratio)))
		outH = max(1, int(math.Round(float64(origH)*ratio)))
		dst = resizeBilinearRGBA(src, outW, outH)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: defaultScreenshotJPEGQuality}); err != nil {
		return compressedScreenshot{
			Data:                pngData,
			MimeType:            "image/png",
			PixelWidth:          origW,
			PixelHeight:         origH,
			OriginalPixelWidth:  origW,
			OriginalPixelHeight: origH,
			ScaleFactor:         origScale,
		}
	}

	return compressedScreenshot{
		Data:                buf.Bytes(),
		MimeType:            "image/jpeg",
		PixelWidth:          outW,
		PixelHeight:         outH,
		OriginalPixelWidth:  origW,
		OriginalPixelHeight: origH,
		ScaleFactor:         origScale * ratio,
	}
}

func resizeBilinearRGBA(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}

	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		if y0 >= srcH {
			y0 = srcH - 1
		}
		if y1 >= srcH {
			y1 = srcH - 1
		}
		wy := sy - float64(y0)
		if wy < 0 {
			wy = 0
		}

		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			if x0 >= srcW {
				x0 = srcW - 1
			}
			if x1 >= srcW {
				x1 = srcW - 1
			}
			wx := sx - float64(x0)
			if wx < 0 {
				wx = 0
			}

			r00, g00, b00, _ := src.At(sb.Min.X+x0, sb.Min.Y+y0).RGBA()
			r10, g10, b10, _ := src.At(sb.Min.X+x1, sb.Min.Y+y0).RGBA()
			r01, g01, b01, _ := src.At(sb.Min.X+x0, sb.Min.Y+y1).RGBA()
			r11, g11, b11, _ := src.At(sb.Min.X+x1, sb.Min.Y+y1).RGBA()

			interp := func(c00, c10, c01, c11 uint32) uint8 {
				top := float64(c00>>8)*(1-wx) + float64(c10>>8)*wx
				bot := float64(c01>>8)*(1-wx) + float64(c11>>8)*wx
				v := top*(1-wy) + bot*wy
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(math.Round(v))
			}

			dst.SetRGBA(x, y, color.RGBA{
				R: interp(r00, r10, r01, r11),
				G: interp(g00, g10, g01, g11),
				B: interp(b00, b10, b01, b11),
				A: 255,
			})
		}
	}
	return dst
}
