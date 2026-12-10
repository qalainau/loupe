package sheet

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"runtime"
	"sync"
)

// Tile represents a single captured image for Contact Sheet composition.
type Tile struct {
	Label      string
	Status     string // PASS, WARN, FAIL, DIFF
	Image      image.Image
	DurationMs int64
}

// DiffResult summarizes a pixel comparison between baseline and current screenshots.
type DiffResult struct {
	Name          string  `json:"name"`
	Changed       bool    `json:"changed"`
	IgnoredPixels int `json:"ignored_pixels,omitempty"`
	ChangedPixels int     `json:"changed_pixels"`
	TotalPixels   int     `json:"total_pixels"`
	DiffPercent   float64 `json:"diff_percent"`
	SizeMismatch  bool    `json:"size_mismatch,omitempty"`
	DiffImagePath string  `json:"diff_image_path,omitempty"`
	DiffImage     image.Image `json:"-"`
}

// WriteContactSheet renders tiles into a single labeled PNG grid with zero external dependencies.
func WriteContactSheet(path string, tiles []Tile) error {
	if len(tiles) == 0 {
		return nil
	}
	cols := 3
	if len(tiles) >= 13 {
		cols = 4
	} else if len(tiles) <= 4 {
		cols = 2
	}
	if len(tiles) == 1 {
		cols = 1
	}
	rows := (len(tiles) + cols - 1) / cols

	const (
		tileW  = 640
		tileH  = 400
		headH  = 34
		pad    = 16
		outerP = 20
	)
	canvasW := outerP*2 + cols*tileW + (cols-1)*pad
	canvasH := outerP*2 + rows*(tileH+headH) + (rows-1)*pad

	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{15, 23, 42, 255}}, image.Point{}, draw.Src)

	drawTile := func(i int, t Tile) {
		c := i % cols
		r := i / cols
		x0 := outerP + c*(tileW+pad)
		y0 := outerP + r*(tileH+headH+pad)

		headRect := image.Rect(x0, y0, x0+tileW, y0+headH)
		draw.Draw(canvas, headRect, &image.Uniform{color.RGBA{30, 41, 59, 255}}, image.Point{}, draw.Src)

		badgeColor := color.RGBA{16, 185, 129, 255} // emerald PASS
		switch t.Status {
		case "WARN", "DIFF":
			badgeColor = color.RGBA{245, 158, 11, 255} // amber
		case "FAIL":
			badgeColor = color.RGBA{239, 68, 68, 255} // rose
		}
		draw.Draw(canvas, image.Rect(x0+10, y0+10, x0+24, y0+24), &image.Uniform{badgeColor}, image.Point{}, draw.Src)

		header := fmt.Sprintf("[%s] %s", t.Status, t.Label)
		if t.DurationMs > 0 {
			header = fmt.Sprintf("%s (%dms)", header, t.DurationMs)
		}
		// Clip header text so it never overflows into adjacent tiles (6*2 = 12px per char).
		maxChars := (tileW - 40) / 12
		if len(header) > maxChars && maxChars > 3 {
			header = header[:maxChars-3] + "..."
		}
		drawString5x7(canvas, x0+32, y0+10, header, color.RGBA{241, 245, 249, 255}, 2)

		bodyRect := image.Rect(x0, y0+headH, x0+tileW, y0+headH+tileH)
		draw.Draw(canvas, bodyRect, &image.Uniform{color.RGBA{2, 6, 23, 255}}, image.Point{}, draw.Src)

		if t.Image != nil {
			thumb := resizeContain(t.Image, tileW, tileH)
			tb := thumb.Bounds()
			ox := x0 + (tileW-tb.Dx())/2
			oy := y0 + headH + (tileH-tb.Dy())/2
			draw.Draw(canvas, image.Rect(ox, oy, ox+tb.Dx(), oy+tb.Dy()), thumb, tb.Min, draw.Src)
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.NumCPU())
	for i, t := range tiles {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			drawTile(i, t)
		}()
	}
	wg.Wait()

	var buf bytes.Buffer
	// The sheet is a large, throw-away overview: a faster compression level gives the same pixels in a bigger file.
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, canvas); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// ComparePNG compares two PNG files and writes a red-highlighted diff image if diffPath != "".
// thresholdPct is the minimum percentage of changed pixels required to mark Changed = true.
func ComparePNG(name, basePath, curPath, diffPath string, thresholdPct float64) (DiffResult, error) {
	baseImg, err := loadPNG(basePath)
	if err != nil {
		return DiffResult{}, err
	}
	curImg, err := loadPNG(curPath)
	if err != nil {
		return DiffResult{}, err
	}
	rects, err := readMasks(basePath, curPath)
	if err != nil {
		return DiffResult{}, err
	}
	res := compareImages(name, baseImg, curImg, thresholdPct, rects)
	if diffPath != "" && res.DiffImage != nil {
		var buf bytes.Buffer
		if err := png.Encode(&buf, res.DiffImage); err != nil {
			return DiffResult{}, err
		}
		if err := os.WriteFile(diffPath, buf.Bytes(), 0o644); err != nil {
			return DiffResult{}, err
		}
		res.DiffImagePath = diffPath
	}
	return res, nil
}

// CompareImages compares two images pixel-by-pixel with minor anti-aliasing tolerance.
func CompareImages(name string, baseImg, curImg image.Image, thresholdPct float64) DiffResult {
	return compareImages(name, baseImg, curImg, thresholdPct, nil)
}

func compareImages(name string, baseImg, curImg image.Image, thresholdPct float64, rects []image.Rectangle) DiffResult {
	bb := baseImg.Bounds()
	cb := curImg.Bounds()
	w := max(bb.Dx(), cb.Dx())
	h := max(bb.Dy(), cb.Dy())
	sizeMismatch := bb.Dx() != cb.Dx() || bb.Dy() != cb.Dy()

	out := image.NewRGBA(image.Rect(0, 0, w, h))
	mask := pixelMask(out.Bounds(), rects)
	ignored := 0
	changed := 0
	total := w * h

	const channelTol = 12 // ignore subtle font/GPU subpixel jitter

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if mask != nil && mask.Pix[y*mask.Stride+x] != 0 {
				ignored++
				out.SetRGBA(x, y, color.RGBA{80,80,80,255})
				continue
			}
			inBase := x < bb.Dx() && y < bb.Dy()
			inCur := x < cb.Dx() && y < cb.Dy()
			if !inBase || !inCur {
				changed++
				out.SetRGBA(x, y, color.RGBA{239, 68, 68, 255})
				continue
			}
			r1, g1, b1, _ := baseImg.At(bb.Min.X+x, bb.Min.Y+y).RGBA()
			r2, g2, b2, _ := curImg.At(cb.Min.X+x, cb.Min.Y+y).RGBA()
			dr := absDiff(int(r1>>8), int(r2>>8))
			dg := absDiff(int(g1>>8), int(g2>>8))
			db := absDiff(int(b1>>8), int(b2>>8))
			if dr > channelTol || dg > channelTol || db > channelTol {
				changed++
				out.SetRGBA(x, y, color.RGBA{239, 68, 68, 255})
			} else {
				// Dimmed grayscale background so red highlights pop clearly for AI vision
				lum := uint8((int(r2>>8)*299 + int(g2>>8)*587 + int(b2>>8)*114) / 1000)
				dim := uint8(int(lum) / 3)
				out.SetRGBA(x, y, color.RGBA{dim, dim, dim, 255})
			}
		}
	}

	total -= ignored
	pct := 0.0
	if total > 0 {
		pct = math.Round((float64(changed)/float64(total)*100)*1000) / 1000
	}
	return DiffResult{
		Name:          name,
		Changed:       sizeMismatch || (changed > 0 && pct >= thresholdPct),
		ChangedPixels: changed,
		IgnoredPixels: ignored,
		TotalPixels:   total,
		DiffPercent:   pct,
		SizeMismatch:  sizeMismatch,
		DiffImage:     out,
	}
}

func loadPNG(path string) (image.Image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(b))
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func resizeContain(src image.Image, maxW, maxH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw == 0 || sh == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	scaleW := float64(maxW) / float64(sw)
	scaleH := float64(maxH) / float64(sh)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	dw := max(1, int(float64(sw)*scale))
	dh := max(1, int(float64(sh)*scale))

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xs := make([]int, dw)
	for x := range xs {
		sx := sb.Min.X + int(float64(x)/scale)
		if sx >= sb.Max.X {
			sx = sb.Max.X - 1
		}
		xs[x] = sx
	}
	rgba, isRGBA := src.(*image.RGBA)
	nrgba, isNRGBA := src.(*image.NRGBA)
	for y := 0; y < dh; y++ {
		sy := sb.Min.Y + int(float64(y)/scale)
		if sy >= sb.Max.Y {
			sy = sb.Max.Y - 1
		}
		drow := dst.Pix[y*dst.Stride : y*dst.Stride+dw*4]
		for x, sx := range xs {
			switch {
			case isRGBA:
				i := rgba.PixOffset(sx, sy)
				copy(drow[x*4:x*4+4], rgba.Pix[i:i+4])
			case isNRGBA && nrgba.Pix[nrgba.PixOffset(sx, sy)+3] == 0xff:
				i := nrgba.PixOffset(sx, sy) // opaque: premultiplied and straight alpha are the same
				copy(drow[x*4:x*4+4], nrgba.Pix[i:i+4])
			default:
				dst.Set(x, y, src.At(sx, sy))
			}
		}
	}
	return dst
}

var font5x7 = map[rune][7]string{
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01110", "10001", "10000", "10000", "10000", "10001", "01110"},
	'D': {"11100", "10010", "10001", "10001", "10001", "10010", "11100"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01110", "10001", "10000", "10111", "10001", "10001", "01110"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I': {"01110", "00100", "00100", "00100", "00100", "00100", "01110"},
	'J': {"00111", "00010", "00010", "00010", "10010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "11011", "10001"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00110", "01000", "10000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"01110", "10000", "11110", "10001", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
	'-': {"00000", "00000", "00000", "11111", "00000", "00000", "00000"},
	'%': {"11001", "11010", "00100", "01000", "10110", "00110", "00000"},
	'[': {"01110", "01000", "01000", "01000", "01000", "01000", "01110"},
	']': {"01110", "00010", "00010", "00010", "00010", "00010", "01110"},
	'(': {"00010", "00100", "01000", "01000", "01000", "00100", "00010"},
	')': {"01000", "00100", "00010", "00010", "00010", "00100", "01000"},
	',': {"00000", "00000", "00000", "00000", "00110", "00100", "01000"},
	'.': {"00000", "00000", "00000", "00000", "00000", "01100", "01100"},
	'/': {"00001", "00010", "00100", "00100", "01000", "10000", "00000"},
	':': {"00000", "00100", "00100", "00000", "00100", "00100", "00000"},
	' ': {"00000", "00000", "00000", "00000", "00000", "00000", "00000"},
}

func drawString5x7(img *image.RGBA, x, y int, s string, col color.RGBA, scale int) {
	cx := x
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		}
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			for colIdx := 0; colIdx < 5; colIdx++ {
				if glyph[row][colIdx] == '1' {
					for dy := 0; dy < scale; dy++ {
						for dx := 0; dx < scale; dx++ {
							img.Set(cx+colIdx*scale+dx, y+row*scale+dy, col)
						}
					}
				}
			}
		}
		cx += 6 * scale
	}
}
