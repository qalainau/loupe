package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

type trialResult struct {
	Name       string   `json:"name"`
	Fragments  []string `json:"fragments,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	Status     string   `json:"status"`
	YAML       string   `json:"yaml,omitempty"`
	FailedStep int      `json:"failed_step,omitempty"`
}

func fragmentWalks(routes []manifest.Route, seed int64, n, depth int) ([]manifest.Route, []trialResult) {
	groups := map[string][]manifest.Route{}
	var paths []string
	for _, r := range routes {
		if r.SideEffects || len(r.Steps) == 0 {
			continue
		}
		if _, ok := groups[r.Path]; !ok {
			paths = append(paths, r.Path)
		}
		groups[r.Path] = append(groups[r.Path], r)
	}
	rng := rand.New(rand.NewSource(seed))
	var out []manifest.Route
	var trials []trialResult
	if len(paths) == 0 {
		return nil, nil
	}
	for i := 0; i < n; i++ {
		path := paths[rng.Intn(len(paths))]
		choices := groups[path]
		r := manifest.Route{Name: fmt.Sprintf("walk-%03d", i+1), Path: path}
		tr := trialResult{Name: r.Name}
		for j := 0; j < depth; j++ {
			fragment := choices[rng.Intn(len(choices))]
			tr.Fragments = append(tr.Fragments, fragment.Name)
			for _, s := range fragment.Steps {
				if s.Outcome != "" {
					s.Outcome = fmt.Sprintf("%d-%s", j, s.Outcome)
				}
				r.Steps = append(r.Steps, s)
			}
		}
		out = append(out, r)
		trials = append(trials, tr)
	}
	return out, trials
}
func runExplore(args []string) error {
	fs := flag.NewFlagSet("explore", flag.ContinueOnError)
	file := fs.String("config", "", "compose non-writing routes in an existing YAML")
	address := fs.String("url", "", "target URL")
	control := fs.String("control-url", "", "known-good URL for discovery and confirmation")
	n := fs.Int("trials", 6, "number of walks")
	depth := fs.Int("depth", 4, "operations or fragments per walk")
	seed := fs.Int64("seed", 1, "deterministic seed")
	out := fs.String("out", ".loupe/explore", "new artifact directory")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if *n < 1 || *n > 256 || *depth < 1 || *depth > 64 {
		return errors.New("trials must be 1..256 and depth 1..64")
	}
	opts := audit.Options{ReadOnly: true, ReuseBrowser: true, Concurrency: 1, SkipIngest: true}
	var routes []manifest.Route
	var rows []trialResult
	var source *yaml.Node
	if *file != "" {
		cfg, src, e := replayConfig(*file)
		if e != nil {
			return e
		}
		opts = cfg
		opts.ReadOnly = true
		source, e = readDoc(src)
		if e != nil {
			return e
		}
		routes, rows = fragmentWalks(opts.RouteSpecs, *seed, *n, *depth)
	}
	if *address != "" {
		opts.BaseURL = *address
	}
	target := opts.BaseURL
	if target == "" {
		return errors.New("provide --url or --config")
	}
	for _, endpoint := range []string{target, *control} {
		if endpoint == "" {
			continue
		}
		u, e := url.Parse(endpoint)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return fmt.Errorf("expected HTTP(S) URL")
		}
	}
	if *file == "" {
		origin := target
		if *control != "" {
			origin = *control
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		walks, e := audit.SurfaceWalks(ctx, origin, opts, *seed, *n, *depth)
		if e != nil {
			return e
		}
		dst, _ := url.Parse(target)
		targetPath := dst.RequestURI()
		if dst.Fragment != "" {
			targetPath += "#" + dst.EscapedFragment()
		}
		for i, w := range walks {
			r := manifest.Route{Name: fmt.Sprintf("walk-%03d", i+1), Path: targetPath, Steps: w.Steps}
			routes = append(routes, r)
			rows = append(rows, trialResult{Name: r.Name, Notes: w.Notes})
		}
		source = &yaml.Node{Kind: yaml.MappingNode}
	}
	if len(routes) == 0 {
		return errors.New("no eligible routes to explore")
	}
	if err := newDir(*out); err != nil {
		return err
	}
	opts.Dark, opts.Mobile, opts.RTL = false, false, false
	opts.Viewports = nil
	opts.AutoInputs = false
	for i, r := range routes {
		row := &rows[i]
		if len(r.Steps) == 0 {
			row.Status = "unverified"
			continue
		}
		opts.RouteSpecs = []manifest.Route{r}
		if *control != "" {
			ctrl, err := controlOptions(opts, *control, r)
			if err != nil {
				return err
			}
			if *file == "" {
				u, _ := url.Parse(*control)
				cr := r
				cr.Path = u.RequestURI()
				if u.Fragment != "" {
					cr.Path += "#" + u.EscapedFragment()
				}
				ctrl.RouteSpecs = []manifest.Route{cr}
			}
			ctrl.OutDir = filepath.Join(*out, r.Name, "control")
			rep, e := audit.Run(context.Background(), ctrl)
			if e != nil {
				return e
			}
			if !fullyRan(rep, r) {
				row.Status = "inconclusive"
				row.Notes = append(row.Notes, "known-good walk failed or skipped")
				continue
			}
		}
		opts.OutDir = filepath.Join(*out, r.Name, "target")
		rep, e := audit.Run(context.Background(), opts)
		if e != nil {
			return e
		}
		if f, ok := firstFailure(rep, ""); ok {
			row.Status = "candidate"
			if *control != "" {
				row.Status = "differential_failure"
			}
			row.FailedStep = f.index + 1
			row.YAML = r.Name + ".yaml"
			if e := writeWalk(source, *file != "", r, *row, target, *seed, filepath.Join(*out, row.YAML)); e != nil {
				return e
			}
		} else if !fullyRan(rep, r) || !verifiedWalk(rep) {
			row.Status = "unverified"
		} else {
			row.Status = "passed"
		}
	}
	result := struct {
		Seed   int64         `json:"seed"`
		Trials []trialResult `json:"trials"`
	}{*seed, rows}
	if e := saveJSON(filepath.Join(*out, "explore.json"), result); e != nil {
		return e
	}
	fmt.Printf("Exploration seed %d: %s\n", *seed, filepath.Join(*out, "explore.json"))
	for _, r := range rows {
		if r.YAML != "" {
			return errFound
		}
	}
	return nil
}

var errFound = errors.New("replayable failures found")

func verifiedWalk(rep *audit.Report) bool {
	rows := coverage(*rep, nil)
	return len(rows) > 0 && !slices.ContainsFunc(rows, func(r operationEvidence) bool { return r.Outcome != "verified" })
}

func fullyRan(rep *audit.Report, r manifest.Route) bool {
	found := false
	for _, s := range rep.Shots {
		if len(s.Spec.Steps) == 0 {
			continue
		}
		found = true
		if s.Status == "FAIL" || len(s.Steps) < len(r.Steps) {
			return false
		}
		for _, x := range s.Steps {
			if !x.OK {
				return false
			}
		}
	}
	return found
}
func controlOptions(opts audit.Options, addr string, r manifest.Route) (audit.Options, error) {
	u, e := url.Parse(addr)
	if e != nil || u.Host == "" {
		return opts, errors.New("invalid control URL")
	}
	for _, path := range append([]string{r.Path}, navigationPaths(r.Steps)...) {
		v, e := url.Parse(path)
		if e != nil || v.IsAbs() || v.Host != "" {
			return opts, errors.New("control replay requires relative routes and navigation")
		}
	}
	remap := func(raw string) string {
		if raw == "" {
			return ""
		}
		v, e := url.Parse(raw)
		if e != nil {
			return raw
		}
		v.Scheme = ""
		v.Host = ""
		return u.ResolveReference(v).String()
	}
	opts.BaseURL = addr
	opts.Cmd = ""
	opts.LoginURL = remap(opts.LoginURL)
	opts.Personas = slices.Clone(opts.Personas)
	for i := range opts.Personas {
		opts.Personas[i].LoginURL = remap(opts.Personas[i].LoginURL)
	}
	peers := map[string]audit.PersonaConfig{}
	for k, v := range opts.Peers {
		v.LoginURL = remap(v.LoginURL)
		peers[k] = v
	}
	opts.Peers = peers
	return opts, nil
}
func writeWalk(source *yaml.Node, fragments bool, r manifest.Route, row trialResult, target string, seed int64, path string) error {
	raw, e := yaml.Marshal(source)
	if e != nil {
		return e
	}
	var doc yaml.Node
	if e = yaml.Unmarshal(raw, &doc); e != nil {
		return e
	}
	root := doc.Content[0]
	steps := &yaml.Node{Kind: yaml.SequenceNode}
	routePath := scalar(strings.ReplaceAll(r.Path, "$", "$$"))
	if fragments {
		byName, e := namedRoutes(root)
		if e != nil {
			return e
		}
		k := 0
		for _, name := range row.Fragments {
			part := byName[name]
			if part == nil {
				return fmt.Errorf("literal route name required to export %q", name)
			}
			routePath = mappingValue(part, "path")
			seq := mappingValue(part, "steps")
			if seq == nil || seq.Kind != yaml.SequenceNode {
				return fmt.Errorf("explicit steps required to export %q", name)
			}
			for _, st := range seq.Content {
				if group := mappingValue(st, "outcome"); group != nil {
					copy := *st
					copy.Content = slices.Clone(st.Content)
					setKey(&copy, "outcome", scalar(r.Steps[k].Outcome))
					st = &copy
				}
				steps.Content = append(steps.Content, st)
				k++
			}
		}
	} else {
		b, e := yaml.Marshal(r.Steps)
		if e != nil {
			return e
		}
		if e = yaml.Unmarshal([]byte(strings.ReplaceAll(string(b), "$", "$$")), steps); e != nil {
			return e
		}
		steps = steps.Content[0]
	}
	entry := &yaml.Node{Kind: yaml.MappingNode}
	setKey(entry, "name", scalar(r.Name))
	setKey(entry, "path", routePath)
	setKey(entry, "steps", steps)
	setKey(root, "routes", &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{entry}})
	setKey(root, "url", scalar(strings.ReplaceAll(target, "$", "$$")))
	setKey(root, "read_only", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	root.HeadComment = fmt.Sprintf("Loupe exploration seed %d", seed)
	b, e := yaml.Marshal(root)
	if e != nil {
		return e
	}
	return freshFile(path, b)
}
