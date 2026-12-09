package sheet

import (
	"image"
	"image/color"
	"path/filepath"
	"testing"
)

func TestMaskUnionAndReset(t *testing.T) {
	a, b := solidImage(10, 10, color.RGBA{A: 255}), solidImage(10, 10, color.RGBA{R: 255, A: 255})
	paths := []string{filepath.Join(t.TempDir(), "before.png"), filepath.Join(t.TempDir(), "after.png")}
	for i, p := range paths {
		if err := WriteMask(p, []image.Rectangle{image.Rect(i, 0, i+4, 10)}); err != nil {
			t.Fatal(err)
		}
	}
	rects, err := readMasks(paths...)
	if err != nil {
		t.Fatal(err)
	}
	r := compareImages("sample", a, b, 1, rects)
	if r.IgnoredPixels != 50 || r.TotalPixels != 50 || r.ChangedPixels != 50 || r.DiffPercent != 100 {
		t.Fatalf("unexpected mask result: %+v", r)
	}
	if err := WriteMask(paths[0], nil); err != nil {
		t.Fatal(err)
	}
	rects, err = readMasks(paths...)
	if err != nil || len(rects) != 1 {
		t.Fatalf("stale mask: %v, %v", rects, err)
	}
}
