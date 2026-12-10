package sheet

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"testing"
)

func solidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestCompareImagesIdenticalAndChanged(t *testing.T) {
	a := solidImage(100, 100, color.RGBA{20, 30, 40, 255})
	b := solidImage(100, 100, color.RGBA{20, 30, 40, 255})

	same := CompareImages("home", a, b, 0.05)
	if same.Changed || same.ChangedPixels != 0 {
		t.Fatalf("expected identical images to be unchanged, got %+v", same)
	}

	// Paint a 20x20 red square (4% of pixels)
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			b.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	diff := CompareImages("home", a, b, 0.05)
	if !diff.Changed || diff.ChangedPixels != 400 || diff.DiffPercent != 4.0 {
		t.Fatalf("expected 400 changed pixels (4.0%%), got %+v", diff)
	}
}

func TestWriteContactSheet(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "sheet.png")
	err := WriteContactSheet(out, []Tile{
		{Label: "home 1440x900", Status: "PASS", Image: solidImage(200, 120, color.RGBA{10, 20, 30, 255}), DurationMs: 120},
		{Label: "home-mobile 390x844", Status: "WARN", Image: solidImage(90, 200, color.RGBA{40, 50, 60, 255}), DurationMs: 95},
	})
	if err != nil {
		t.Fatalf("WriteContactSheet: %v", err)
	}
}

func TestCompareImagesInclusiveThreshold(t *testing.T) {
	base := solidImage(10, 10, color.RGBA{A: 255})
	cur := solidImage(10, 10, color.RGBA{A: 255})
	if CompareImages("same", base, cur, 0).Changed {
		t.Fatal("identical images marked as changed at zero threshold")
	}
	cur.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	if !CompareImages("boundary", base, cur, 1).Changed || CompareImages("below", base, cur, 1.01).Changed {
		t.Fatal("one changed pixel out of 100 must meet 1% but not 1.01%")
	}
}

// resizeContain reads RGBA and opaque NRGBA pixels directly; the result must be the same as converting every pixel through At.
func TestResizeContainFastPathsMatchGenericConversion(t *testing.T) {
	naive := func(src image.Image, maxW, maxH int) *image.RGBA {
		sb := src.Bounds()
		scale := math.Min(float64(maxW)/float64(sb.Dx()), float64(maxH)/float64(sb.Dy()))
		dw, dh := max(1, int(float64(sb.Dx())*scale)), max(1, int(float64(sb.Dy())*scale))
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		for y := 0; y < dh; y++ {
			sy := min(sb.Min.Y+int(float64(y)/scale), sb.Max.Y-1)
			for x := 0; x < dw; x++ {
				sx := min(sb.Min.X+int(float64(x)/scale), sb.Max.X-1)
				dst.Set(x, y, src.At(sx, sy))
			}
		}
		return dst
	}
	rgba := image.NewRGBA(image.Rect(0, 0, 301, 203))
	nrgbaOpaque := image.NewNRGBA(image.Rect(0, 0, 301, 203))
	nrgbaMixed := image.NewNRGBA(image.Rect(0, 0, 301, 203))
	for i := 0; i < len(rgba.Pix); i += 4 {
		v := byte(i * 7 / 4)
		copy(rgba.Pix[i:i+4], []byte{v, v + 31, v + 77, 255})
		copy(nrgbaOpaque.Pix[i:i+4], []byte{v, v + 31, v + 77, 255})
		copy(nrgbaMixed.Pix[i:i+4], []byte{v, v + 31, v + 77, byte(i / 4 % 256)})
	}
	for name, src := range map[string]image.Image{"rgba": rgba, "nrgba opaque": nrgbaOpaque, "nrgba with alpha": nrgbaMixed} {
		got, want := resizeContain(src, 64, 40), naive(src, 64, 40)
		if got.Bounds() != want.Bounds() || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: resizeContain differs from the per-pixel conversion", name)
		}
	}
}
