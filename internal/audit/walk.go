package audit

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"slices"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

type Walk struct {
	Steps []manifest.Step
	Notes []string
}

func SurfaceWalks(ctx context.Context, address string, opts Options, seed int64, trials, depth int) ([]Walk, error) {
	rng := rand.New(rand.NewSource(seed))
	var walks []Walk
	err := withFormPage(ctx, address, opts, func(b *cdp.Browser, source *cdp.Client, snapshot func() map[string]replayResource) error {
		var location string
		if err := readJS(ctx, source, "location.href", &location); err != nil {
			return err
		}
		a, e := url.Parse(address)
		if e != nil {
			return e
		}
		if a.Path == "" {
			a.Path = "/"
		}
		if location != a.String() {
			return fmt.Errorf("discovery reached a different URL; use the final form URL and appropriate credentials")
		}
		resources := snapshot()
		for i := 0; i < trials; i++ {
			w := Walk{}
			err := withInputReplay(ctx, b, source, ShotSpec{Width: 1440, Height: 900}, resources, func(copy *cdp.Client, begin func()) error {
				begin()
				for j := 0; j < depth; j++ {
					before, e := observe(ctx, copy)
					if e != nil {
						return e
					}
					for _, note := range before.Notes {
						if !slices.Contains(w.Notes, note) {
							w.Notes = append(w.Notes, note)
						}
					}
					if len(before.Moves) == 0 {
						w.Notes = append(w.Notes, "no further discoverable operation")
						break
					}
					m := before.Moves[rng.Intn(len(before.Moves))]
					_, fail := runSteps(ctx, copy, "", ShotSpec{Steps: []manifest.Step{m.Op}}, nil, nil, false, func(string) (string, error) { return "", nil })
					if len(fail) > 0 {
						return fmt.Errorf("unavailable operation %s: %s", m.Kind, fail[0])
					}
					waitStable(ctx, copy, 40, 600)
					after, e := observe(ctx, copy)
					if e != nil {
						return e
					}
					checks := append(append([]manifest.Step{}, m.Expect...), effects(before, after)...)
					label := fmt.Sprintf("walk-%d", j+1)
					op := m.Op
					op.Outcome = label
					w.Steps = append(w.Steps, op)
					for _, check := range checks {
						check.Outcome = label
						w.Steps = append(w.Steps, check)
					}
					if len(checks) == 0 {
						w.Notes = append(w.Notes, fmt.Sprintf("no observed outcome for %s on %s", op.Action, op.Selector))
					}
				}
				return nil
			})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				w.Notes = append(w.Notes, err.Error())
				w.Steps = nil
			}
			walks = append(walks, w)
		}
		return nil
	})
	return walks, err
}
