package audit

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

//go:embed explore_surface.js
var exploreSurfaceJS string

type controlState struct {
	Shown, Disabled       bool
	Checked, Active, Open *bool
	Choice                *int
	Order                 []string
}
type optionMove struct {
	Kind   string
	Op     manifest.Step
	Expect []manifest.Step
}
type surface struct {
	States map[string]controlState
	Moves  []optionMove
	Notes  []string
}
type branch struct {
	before surface
	path   []manifest.Step
	depth  int
}

func stateKey(s surface) string { b, _ := json.Marshal(s.States); return string(b) }

func observe(ctx context.Context, c *cdp.Client) (surface, error) {
	var s surface
	err := readJS(ctx, c, exploreSurfaceJS, &s)
	return s, err
}

func effects(before, after surface) []manifest.Step {
	var keys []string
	for k := range after.States {
		keys = append(keys, k)
	}
	for k := range before.States {
		if _, ok := after.States[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []manifest.Step
	for _, k := range keys {
		b, a := before.States[k], after.States[k]
		action, value := "", ""
		switch {
		case a.Shown && !b.Shown:
			action = "wait_visible"
		case b.Shown && !a.Shown:
			action = "wait_hidden"
		case a.Shown && b.Shown && a.Disabled != b.Disabled:
			action = "assert_enabled"
			if a.Disabled {
				action = "assert_disabled"
			}
		case len(a.Order) > 1 && strings.Join(a.Order, "\x00") != strings.Join(b.Order, "\x00"):
			raw, _ := json.Marshal(a.Order)
			action, value = "assert_order", string(raw)
		}
		if action != "" {
			out = append(out, manifest.Step{Action: action, Selector: k, Value: value})
		}
	}
	return out
}

// Read response IDs in the discovery tab so exploration never needs a second live request.
func recordResponses(ctx context.Context, cl *cdp.Client) func() map[string]replayResource {
	var mu sync.Mutex
	resources := map[string]replayResource{}
	go func() {
		methods := map[string]string{}
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-cl.Events:
				if !ok {
					return
				}
				var p struct {
					RequestID, Type string
					Request         struct{ Method string }
					Response        struct {
						URL, MimeType string
						Status        int
						Headers       map[string]string
					}
				}
				switch ev.Method {
				case "Network.requestWillBeSent":
					if json.Unmarshal(ev.Params, &p) == nil {
						methods[p.RequestID] = p.Request.Method
					}
				case "Network.responseReceived":
					if json.Unmarshal(ev.Params, &p) == nil && methods[p.RequestID] == "GET" && p.Response.Status >= 200 && p.Response.Status < 300 {
						mu.Lock()
						resources[p.Response.URL] = replayResource{p.RequestID, p.Type, p.Response.MimeType, p.Response.Status, p.Response.Headers}
						mu.Unlock()
					}
				}
			}
		}
	}()
	return func() map[string]replayResource { mu.Lock(); defer mu.Unlock(); return cloneResources(resources) }
}

func discoverTransitions(ctx context.Context, b *cdp.Browser, cl *cdp.Client, r *manifest.Route, resources map[string]replayResource, budget, depth int) error {
	initial, err := observe(ctx, cl)
	if err != nil {
		return err
	}
	graph := &manifest.Exploration{Paths: map[string][]manifest.Step{}, Notes: initial.Notes}
	r.Form.Exploration = graph
	if len(initial.Moves) == 0 {
		return nil
	}
	seen := map[string]bool{stateKey(initial): true}
	queue := []branch{{before: initial}}
	fieldSeen := map[string]bool{}
	for _, f := range r.FieldValidation {
		fieldSeen[f.Field] = true
	}
	notes := map[string]bool{}
	note := func(s string) {
		if !notes[s] {
			notes[s] = true
			graph.Notes = append(graph.Notes, s)
		}
	}
	tests := map[string]bool{}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, m := range current.before.Moves {
			if graph.Tried >= budget {
				note(fmt.Sprintf("Transition budget %d reached; additional paths not explored", budget))
				return nil
			}
			graph.Tried++
			path := append(append([]manifest.Step{}, current.path...), m.Op)
			var after surface
			var live manifest.Route
			err := withInputReplay(ctx, b, cl, ShotSpec{Width: 1440, Height: 900}, resources, func(copy *cdp.Client, begin func()) error {
				root, e := observe(ctx, copy)
				if e != nil {
					return e
				}
				if stateKey(root) != stateKey(initial) {
					return fmt.Errorf("initial replay state differs")
				}
				begin()
				_, fail := runSteps(ctx, copy, "", ShotSpec{Steps: path}, nil, nil, false, func(string) (string, error) { return "", nil })
				if len(fail) > 0 {
					return fmt.Errorf("%s", fail[0])
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(48 * time.Millisecond):
				}
				after, e = observe(ctx, copy)
				if e != nil {
					return e
				}
				return readJS(ctx, copy, discoverFormJS, &live)
			})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			checks := append([]manifest.Step{}, m.Expect...)
			if err != nil {
				note("Offline exploration incomplete: " + m.Op.Selector + " (" + err.Error() + ")")
				if strings.Contains(err.Error(), "initial replay state differs") {
					return nil
				}
			} else {
				checks = append(checks, effects(current.before, after)...)
				for _, f := range live.FieldValidation {
					if !fieldSeen[f.Field] {
						r.FieldValidation = append(r.FieldValidation, f)
						fieldSeen[f.Field] = true
					}
					if f.Visible != nil && *f.Visible && !initial.States[f.Selector].Shown {
						if _, ok := graph.Paths[f.Field]; !ok {
							graph.Paths[f.Field] = append([]manifest.Step{}, path...)
						}
					}
				}
				key := stateKey(after)
				if !seen[key] && len(after.Moves) > 0 {
					seen[key] = true
					if current.depth+1 < depth {
						queue = append(queue, branch{after, path, current.depth + 1})
					} else {
						note(fmt.Sprintf("Depth %d reached; deeper combinations not explored", depth))
					}
				}
			}
			if len(checks) == 0 {
				note("No observable result for " + m.Kind + " on " + m.Op.Selector)
				continue
			}
			// Equivalent outcomes reached through a different setup need only one shortest scenario.
			signature, _ := json.Marshal([]any{m.Op, checks})
			if tests[string(signature)] {
				continue
			}
			tests[string(signature)] = true
			name := fmt.Sprintf("%s-%d", m.Kind, len(graph.Scenarios)+1)
			verified := append([]manifest.Step{}, path...)
			verified[len(verified)-1].Outcome = name
			for _, st := range checks {
				st.Outcome = name
				verified = append(verified, st)
			}
			graph.Scenarios = append(graph.Scenarios, manifest.Route{Name: name, Steps: verified})
		}
	}
	return nil
}
