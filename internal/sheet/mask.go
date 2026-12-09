package sheet

import (
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"os"
)

func WriteMask(pngPath string, rects []image.Rectangle) error {
	path := pngPath + ".mask.json"
	if len(rects) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(rects)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0644)
}

func readMasks(paths ...string) ([]image.Rectangle, error) {
	var rects []image.Rectangle
	for _, path := range paths {
		b, err := os.ReadFile(path + ".mask.json")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var saved []image.Rectangle
		if err := json.Unmarshal(b, &saved); err != nil {
			return nil, fmt.Errorf("read mask for %s: %w", path, err)
		}
		rects = append(rects, saved...)
	}
	return rects, nil
}

func pixelMask(bounds image.Rectangle, rects []image.Rectangle) *image.Alpha {
	if len(rects) == 0 {
		return nil
	}
	mask := image.NewAlpha(bounds)
	for _, r := range rects {
		draw.Draw(mask, r.Intersect(bounds), image.Opaque, image.Point{}, draw.Src)
	}
	return mask
}
