package audit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/sheet"
)

// writeScreenshot leaves the original pixels intact. Diff uses the accompanying
// viewport coordinates, including for snap, filmstrip and failed-step captures.
func writeScreenshot(ctx context.Context, browser *cdp.Browser, cl *cdp.Client, path string, selectors []string) (image.Image, error) {
	raw, rects, err := captureScreenshot(ctx, browser, cl, selectors)
	if err != nil {
		return nil, err
	}
	var shot struct{ Data string }
	if err := json.Unmarshal(raw, &shot); err != nil {
		return nil, err
	}
	b, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, b, 0644); err != nil {
		return nil, err
	}
	return img, sheet.WriteMask(path, rects)
}

func captureScreenshot(ctx context.Context, browser *cdp.Browser, cl *cdp.Client, selectors []string) (json.RawMessage, []image.Rectangle, error) {
	// Tabs capture in parallel: every page has focus emulation (cdp.DialPage), so it renders and captures without being
	// the foreground tab, and parallel captures of different pages do not corrupt each other's pixels.
	defer stage("captureScreenshot")()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var rects []image.Rectangle
	if len(selectors) > 0 {
		names, _ := json.Marshal(selectors)
		expr := fmt.Sprintf(`(() => {
			const v = visualViewport;
			const rects = [];
			for (const selector of %s) {
				for (const el of document.querySelectorAll(selector)) {
					for (const r of el.getClientRects()) {
						if (r.width <= 0 || r.height <= 0) continue;
						rects.push({
							Min: {X: Math.floor((r.left-v.offsetLeft)*v.scale), Y: Math.floor((r.top-v.offsetTop)*v.scale)},
							Max: {X: Math.ceil((r.right-v.offsetLeft)*v.scale), Y: Math.ceil((r.bottom-v.offsetTop)*v.scale)}
						});
					}
				}
			}
			return rects;
		})()`, names)
		raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true})
		if err != nil {
			return nil, nil, err
		}
		var response struct {
			Result           struct{ Value []image.Rectangle }
			ExceptionDetails *struct{ Exception struct{ Description string } }
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return nil, nil, err
		}
		if response.ExceptionDetails != nil {
			return nil, nil, fmt.Errorf("ignore_selectors: %s", response.ExceptionDetails.Exception.Description)
		}
		rects = response.Result.Value
	}
	raw, err := cl.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png", "optimizeForSpeed": true})
	if err != nil {
		return nil, nil, err
	}
	return raw, rects, nil
}
