package audit

import (
	"fmt"
	"regexp"
	"strings"
)

type Viewport struct {
	Name   string `json:"name" yaml:"name"`
	Width  int    `json:"width" yaml:"width"`
	Height int    `json:"height" yaml:"height"`
	Dark   bool   `json:"dark,omitempty" yaml:"dark"`
	Mobile bool   `json:"mobile,omitempty" yaml:"mobile"`
	RTL    bool   `json:"rtl,omitempty" yaml:"rtl"`
	// Touch turns on touch emulation ((pointer: coarse), ontouchstart, maxTouchPoints). Unset, it follows mobile; set it to
	// true for a narrow desktop-style viewport that should still be a touch device.
	Touch *bool `json:"touch,omitempty" yaml:"touch"`
	// Media lists extra emulated media features (Emulation.setEmulatedMedia), e.g. prefers-reduced-motion: reduce.
	Media map[string]string `json:"media,omitempty" yaml:"media"`
}

var viewportName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func ValidateViewports(views []Viewport) error {
	seen := make(map[string]bool)
	for i, v := range views {
		if !viewportName.MatchString(v.Name) || seen[v.Name] {
			return fmt.Errorf("viewports[%d].name must be unique and use letters, digits, '-' or '_'", i)
		}
		if v.Width <= 0 || v.Height <= 0 {
			return fmt.Errorf("viewports[%d] needs positive width and height", i)
		}
		if v.Touch != nil && !*v.Touch && v.Mobile {
			return fmt.Errorf("viewports[%d]: touch: false conflicts with mobile: true (a mobile viewport is a touch device)", i)
		}
		seen[v.Name] = true
	}
	return nil
}

func viewportSpecs(spec ShotSpec, views []Viewport) []ShotSpec {
	if len(views) == 0 {
		return []ShotSpec{spec}
	}
	checksOnly := true
	for _, st := range spec.Steps {
		if !(strings.HasPrefix(st.Action, "assert_") || strings.HasPrefix(st.Action, "wait_") || st.Action == "stays" || st.Action == "looks") {
			checksOnly = false
			break
		}
	}
	var specs []ShotSpec
	for i, v := range views {
		variant := spec
		variant.Name += "-" + v.Name
		variant.Width, variant.Height = v.Width, v.Height
		variant.Dark, variant.Mobile, variant.RTL = v.Dark, v.Mobile, v.RTL
		variant.Touch = v.touchOn()
			variant.Media, variant.Variant = v.Media, v.Name
		// Keep the existing guarantee that viewport variants do not repeat mutating actions.
		if i > 0 && !checksOnly {
			variant.Steps = nil
		}
		specs = append(specs, variant)
	}
	return specs
}

// touchOn is the viewport's touch setting with the default (follow mobile) applied.
func (v Viewport) touchOn() bool {
	if v.Touch != nil {
		return *v.Touch
	}
	return v.Mobile
}
