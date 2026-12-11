package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

// SaveArgs are the arguments of loupe_save.
type SaveArgs struct {
	Config string          `json:"config"`
	URL    string          `json:"url"`
	Route  string          `json:"route"`
	Name   string          `json:"name"`
	Steps  json.RawMessage `json:"steps"`
	Run    bool            `json:"run"`
}

type routeItem struct {
	Name  string          `yaml:"name"`
	Path  string          `yaml:"path"`
	Steps []manifest.Step `yaml:"steps"`
}

// SaveText validates the scenario (and runs it when run is true; only a PASS is saved), then adds it to the
// routes: list of loupe.yaml without touching anything else in the file.
func SaveText(ctx context.Context, a SaveArgs) (string, error) {
	steps, err := validateScenario(a.Route, a.Steps)
	if err != nil {
		return "", err
	}
	name := strings.Trim(unsafeName.ReplaceAllString(strings.TrimSpace(a.Name), "-"), "-")
	if name == "" {
		return "", fmt.Errorf("name is required (a short slug such as product-name-keeps-input)")
	}
	path := a.Config
	if path == "" {
		for _, n := range config.DefaultNames {
			if _, err := os.Stat(n); err == nil {
				path = n
				break
			}
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		return "", fmt.Errorf("%s is JSON: loupe_save edits YAML only", path)
	}
	var prefix string
	if a.Run {
		t, err := loadTarget(a.Config, a.URL)
		if err != nil {
			return "", err
		}
		res, err := runScenario(ctx, t, a.Route, name, steps)
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(res, "PASS") {
			return "NOT SAVED: the scenario did not pass.\n" + res, nil
		}
		prefix = strings.SplitN(res, "\n", 2)[0] + "\n"
	}
	if path == "" {
		if a.URL == "" {
			return "", fmt.Errorf("no loupe.yaml found: pass url to create one")
		}
		path = "loupe.yaml"
	}
	var src []byte
	created := false
	if b, err := os.ReadFile(path); err == nil {
		src = b
	} else if os.IsNotExist(err) {
		if a.URL == "" {
			return "", fmt.Errorf("%s does not exist: pass url to create it", path)
		}
		src = []byte("url: " + a.URL + "\n")
		created = true
	} else {
		return "", err
	}
	out, res, err := upsertRoute(src, routeItem{Name: name, Path: a.Route, Steps: steps})
	if err != nil {
		return "", err
	}
	if err := writeChecked(path, out); err != nil {
		return "", err
	}
	verb := fmt.Sprintf("appended %d lines", res.added)
	if res.replaced > 0 {
		verb = fmt.Sprintf("replaced %d lines with %d (same route and name)", res.replaced, res.added)
	}
	if created {
		verb = fmt.Sprintf("created the file with %d lines of routes", res.added)
	}
	return fmt.Sprintf("%ssaved %q on %s: %s (%s now has %s)", prefix, name, a.Route, verb, filepath.Base(path), plural(countScenarios(out), "scenario")), nil
}

// countScenarios counts the routes: entries of a config that have steps.
func countScenarios(src []byte) int {
	var doc struct {
		Routes []struct {
			Steps []any `yaml:"steps"`
		} `yaml:"routes"`
	}
	if yaml.Unmarshal(src, &doc) != nil {
		return 0
	}
	n := 0
	for _, r := range doc.Routes {
		if len(r.Steps) > 0 {
			n++
		}
	}
	return n
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// writeChecked writes out next to path, validates the config in that copy, and only then moves it into place.
func writeChecked(path string, out []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".loupe-save-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, _, err := config.ValidateWithWarnings(tmp.Name()); err != nil {
		return fmt.Errorf("the result would not be a valid config, nothing was written: %w", err)
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type upsertResult struct{ added, replaced int }

var emptyFlowRoutes = regexp.MustCompile(`^(\s*routes:)[ \t]*\[\s*\](.*)$`)

// upsertRoute adds item to the top-level routes: list of src as text: the lines of the file stay as they are, the
// new entry goes after the last one (or replaces the entry with the same path and name).
func upsertRoute(src []byte, item routeItem) ([]byte, upsertResult, error) {
	eol := "\n"
	if bytes.Contains(src, []byte("\r\n")) {
		eol = "\r\n"
	}
	text := string(src)
	var lines []string
	if text != "" {
		lines = strings.SplitAfter(text, "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
		lines[n-1] += eol
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, upsertResult{}, fmt.Errorf("the config is not valid YAML: %w", err)
	}
	var root *yaml.Node
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		root = doc.Content[0]
		if root.Kind != yaml.MappingNode {
			return nil, upsertResult{}, fmt.Errorf("the config's top level is not a mapping")
		}
	}

	var routesKey, routesVal *yaml.Node
	nextKeyLine := len(lines) + 1
	if root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "routes" {
				routesKey, routesVal = root.Content[i], root.Content[i+1]
				if i+2 < len(root.Content) {
					nextKeyLine = root.Content[i+2].Line
				}
				break
			}
		}
	}

	block := renderItem(item, 2, eol)
	if routesKey == nil {
		out := append([]string{}, lines...)
		out = append(out, "routes:"+eol)
		out = append(out, block...)
		return []byte(strings.Join(out, "")), upsertResult{added: len(block) + 1}, nil
	}

	insertAt := func(idx int, indent int) ([]byte, upsertResult, error) {
		b := renderItem(item, indent, eol)
		out := append(append(append([]string{}, lines[:idx]...), b...), lines[idx:]...)
		return []byte(strings.Join(out, "")), upsertResult{added: len(b)}, nil
	}

	switch {
	case routesVal.Kind == yaml.ScalarNode && routesVal.Tag == "!!null":
		return insertAt(routesKey.Line, 2)
	case routesVal.Kind != yaml.SequenceNode:
		return nil, upsertResult{}, fmt.Errorf("routes: is not a list")
	case routesVal.Style&yaml.FlowStyle != 0:
		if len(routesVal.Content) > 0 {
			return nil, upsertResult{}, fmt.Errorf("routes: is written as an inline [..] list; make it a block list first")
		}
		idx := routesKey.Line - 1
		m := emptyFlowRoutes.FindStringSubmatch(strings.TrimRight(lines[idx], "\r\n"))
		if m == nil {
			return nil, upsertResult{}, fmt.Errorf("routes: [] could not be rewritten safely")
		}
		lines[idx] = m[1] + m[2] + eol
		return insertAt(idx+1, 2)
	case len(routesVal.Content) == 0:
		return insertAt(routesKey.Line, 2)
	}

	first := routesVal.Content[0]
	indent := leadingSpaces(lines[first.Line-1])
	if !strings.HasPrefix(strings.TrimLeft(lines[first.Line-1], " "), "-") {
		indent = 2
	}
	for i, entry := range routesVal.Content {
		if entry.Kind != yaml.MappingNode || !sameRoute(entry, item) {
			continue
		}
		start := entry.Line - 1
		bound := nextKeyLine - 1
		if i+1 < len(routesVal.Content) {
			bound = routesVal.Content[i+1].Line - 1
		}
		end := contentEnd(lines, start, bound)
		b := renderItem(item, indent, eol)
		out := append(append(append([]string{}, lines[:start]...), b...), lines[end:]...)
		return []byte(strings.Join(out, "")), upsertResult{added: len(b), replaced: end - start}, nil
	}
	last := routesVal.Content[len(routesVal.Content)-1]
	return insertAt(contentEnd(lines, last.Line-1, nextKeyLine-1), indent)
}

// contentEnd is the index after the last line of the block that starts at start and ends before bound that holds
// content (not a blank line or a comment on its own).
func contentEnd(lines []string, start, bound int) int {
	if bound > len(lines) {
		bound = len(lines)
	}
	for i := bound - 1; i > start; i-- {
		t := strings.TrimSpace(lines[i])
		if t != "" && !strings.HasPrefix(t, "#") {
			return i + 1
		}
	}
	return start + 1
}

func leadingSpaces(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

func sameRoute(entry *yaml.Node, item routeItem) bool {
	var name, path string
	for i := 0; i+1 < len(entry.Content); i += 2 {
		switch entry.Content[i].Value {
		case "name":
			name = entry.Content[i+1].Value
		case "path":
			path = entry.Content[i+1].Value
		}
	}
	return name == item.Name && strings.TrimRight(path, "/") == strings.TrimRight(item.Path, "/")
}

// renderItem is the YAML of one routes: entry, every line indented by indent spaces and ending in eol. Dollar signs
// are doubled because config files expand ${VAR} when they are read.
func renderItem(item routeItem, indent int, eol string) []string {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode([]routeItem{item})
	_ = enc.Close()
	raw := strings.ReplaceAll(buf.String(), "$", "$$")
	pad := strings.Repeat(" ", indent)
	var out []string
	for _, l := range strings.Split(strings.TrimRight(raw, "\n"), "\n") {
		if l == "" {
			out = append(out, eol)
			continue
		}
		out = append(out, pad+l+eol)
	}
	return out
}
