package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func elementCenter(ctx context.Context, cl *cdp.Client, sel, label, text string) (point, error) {
	expr := fmt.Sprintf(`(() => {
		%s
		const el = findEl(%s, %s, %s);
		if (!el) return JSON.stringify({ err: 'element not found' });
		el.scrollIntoView({ block: 'center', inline: 'center' });
		const r = el.getBoundingClientRect();
		return JSON.stringify({ x: r.left + r.width / 2, y: r.top + r.height / 2 });
	})()`, locateElementJS, jsStr(sel), jsStr(label), jsStr(text))

	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return point{}, err
	}
	var wrap struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &wrap)
	var out struct {
		X   float64 `json:"x"`
		Y   float64 `json:"y"`
		Err string  `json:"err"`
	}
	if err := json.Unmarshal([]byte(wrap.Result.Value), &out); err != nil {
		return point{}, err
	}
	if out.Err != "" {
		return point{}, fmt.Errorf("%s", out.Err)
	}
	return point{X: out.X, Y: out.Y}, nil
}

// dispatchDrag performs a real CDP mouse drag (mousePressed -> interpolated mouseMoved -> mouseReleased).
// Works with Pointer Events, Mouse Events, Canvas schedulers, and HTML5/React/Livewire drag & drop.
func dispatchDrag(ctx context.Context, cl *cdp.Client, from, to point, steps int) error {
	if steps < 4 {
		steps = 8
	}
	if _, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": from.X, "y": from.Y,
	}); err != nil {
		return err
	}
	if _, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": from.X, "y": from.Y, "button": "left", "buttons": 1, "clickCount": 1,
	}); err != nil {
		return err
	}
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		cx := from.X + (to.X-from.X)*t
		cy := from.Y + (to.Y-from.Y)*t
		if _, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseMoved", "x": cx, "y": cy, "button": "left", "buttons": 1,
		}); err != nil {
			return err
		}
		time.Sleep(12 * time.Millisecond)
	}
	_, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": to.X, "y": to.Y, "button": "left", "buttons": 0, "clickCount": 1,
	})
	return err
}

func dispatchDblClick(ctx context.Context, cl *cdp.Client, p point) error {
	for clickCount := 1; clickCount <= 2; clickCount++ {
		if _, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mousePressed", "x": p.X, "y": p.Y, "button": "left", "buttons": 1, "clickCount": clickCount,
		}); err != nil {
			return err
		}
		if _, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseReleased", "x": p.X, "y": p.Y, "button": "left", "buttons": 0, "clickCount": clickCount,
		}); err != nil {
			return err
		}
	}
	return nil
}

func dispatchWheel(ctx context.Context, cl *cdp.Client, p point, dx, dy int) error {
	_, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type":   "mouseWheel",
		"x":      p.X,
		"y":      p.Y,
		"deltaX": dx,
		"deltaY": dy,
	})
	return err
}

// dispatchKeyCombo sends real CDP keyDown / keyUp events supporting modifiers like "Meta+K", "Control+Enter", "Shift+Tab", "Escape".
func dispatchKeyCombo(ctx context.Context, cl *cdp.Client, combo string) error {
	parts := strings.Split(combo, "+")
	modifiers := 0 // Alt=1, Ctrl=2, Meta=4, Shift=8
	key := parts[len(parts)-1]
	for _, mod := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(mod)) {
		case "alt", "option":
			modifiers |= 1
		case "ctrl", "control":
			modifiers |= 2
		case "meta", "cmd", "command":
			modifiers |= 4
		case "shift":
			modifiers |= 8
		}
	}

	keyDef := map[string]struct {
		code string
		vk   int
		text string
	}{
		"Enter":      {"Enter", 13, "\r"},
		"Escape":     {"Escape", 27, ""},
		"Tab":        {"Tab", 9, ""},
		"Backspace":  {"Backspace", 8, ""},
		"Delete":     {"Delete", 46, ""},
		"ArrowUp":    {"ArrowUp", 38, ""},
		"ArrowDown":  {"ArrowDown", 40, ""},
		"ArrowLeft":  {"ArrowLeft", 37, ""},
		"ArrowRight": {"ArrowRight", 39, ""},
		"Space":      {"Space", 32, " "},
	}

	params := map[string]any{
		"type":      "keyDown",
		"key":       key,
		"modifiers": modifiers,
	}
	if def, ok := keyDef[key]; ok {
		params["code"] = def.code
		params["windowsVirtualKeyCode"] = def.vk
		params["nativeVirtualKeyCode"] = def.vk
		if def.text != "" && modifiers == 0 {
			params["text"] = def.text
		}
	} else if len(key) == 1 {
		upper := strings.ToUpper(key)
		params["code"] = "Key" + upper
		params["windowsVirtualKeyCode"] = int(upper[0])
		params["nativeVirtualKeyCode"] = int(upper[0])
		if modifiers == 0 || modifiers == 8 {
			params["text"] = key
		}
	}

	if _, err := cl.Call(ctx, "Input.dispatchKeyEvent", params); err != nil {
		return err
	}
	upParams := make(map[string]any, len(params))
	for k, v := range params {
		upParams[k] = v
	}
	upParams["type"] = "keyUp"
	delete(upParams, "text")
	_, err := cl.Call(ctx, "Input.dispatchKeyEvent", upParams)
	return err
}
