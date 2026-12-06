package sheet

import (
	"image"
	"image/color"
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
