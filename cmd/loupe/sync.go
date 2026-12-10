package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const provenance = "loupe-generated="

func routeHash(n *yaml.Node) (string, error) {
	var v any
	if err := n.Decode(&v); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}
func stampRoutes(raw []byte, count int) ([]byte, error) {
	var d yaml.Node
	if err := yaml.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	if len(d.Content) != 1 {
		return nil, errors.New("empty generated config")
	}
	seq := mappingValue(d.Content[0], "routes")
	if seq == nil {
		if count == 0 {
			return raw, nil
		}
		return nil, errors.New("missing generated routes")
	}
	for i, n := range seq.Content {
		if i >= count {
			break
		}
		h, e := routeHash(n)
		if e != nil {
			return nil, e
		}
		mappingValue(n, "name").LineComment = provenance + h
	}
	return yaml.Marshal(&d)
}
func stamped(n *yaml.Node) string {
	name := mappingValue(n, "name")
	if name == nil {
		return ""
	}
	comment := strings.TrimSpace(strings.TrimLeft(name.LineComment, "#"))
	if !strings.HasPrefix(comment, provenance) {
		return ""
	}
	return strings.TrimPrefix(comment, provenance)
}

// Three-way route comparison preserves local edits and reports conflicting regeneration.
func annotated(n *yaml.Node) bool {
	for _, comment := range []string{n.HeadComment, n.LineComment, n.FootComment} {
		for _, line := range strings.Split(comment, "\n") {
			t := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if t != "" && !strings.HasPrefix(t, provenance) {
				return true
			}
		}
	}
	for _, child := range n.Content {
		if annotated(child) {
			return true
		}
	}
	return false
}
func mergeGenerated(root, latest, base *yaml.Node, prune bool) ([]string, error) {
	current, e := namedRoutes(root)
	if e != nil {
		return nil, e
	}
	next, e := namedRoutes(latest)
	if e != nil {
		return nil, e
	}
	var old map[string]*yaml.Node
	if base != nil {
		old, e = namedRoutes(base)
		if e != nil {
			return nil, e
		}
	}
	seq := mappingValue(root, "routes")
	kept := make([]*yaml.Node, 0, len(seq.Content))
	var conflicts []string
	for _, r := range seq.Content {
		name := mappingValue(r, "name").Value
		updated := next[name]
		prev := stamped(r)
		if b := old[name]; b != nil {
			prev, e = routeHash(b)
			if e != nil {
				return nil, e
			}
		}
		cur, e := routeHash(r)
		if e != nil {
			return nil, e
		}
		if updated == nil {
			if !prune {
				kept = append(kept, r)
				continue
			}
			if prev != "" && prev == cur && !annotated(r) {
				continue
			}
			if prev != "" {
				conflicts = append(conflicts, name)
			}
			kept = append(kept, r)
			continue
		}
		h, e := routeHash(updated)
		if e != nil {
			return nil, e
		}
		switch {
		case prev != "" && cur == prev && !annotated(r):
			kept = append(kept, updated)
		case h == cur:
			kept = append(kept, r)
		case h == prev:
			kept = append(kept, r)
		default:
			conflicts = append(conflicts, name)
			kept = append(kept, r)
		}
	}
	for _, r := range mappingValue(latest, "routes").Content {
		name := mappingValue(r, "name").Value
		if current[name] == nil {
			if b := old[name]; b != nil {
				oldHash, e := routeHash(b)
				if e != nil {
					return nil, e
				}
				h, e := routeHash(r)
				if e != nil {
					return nil, e
				}
				if h != oldHash {
					conflicts = append(conflicts, name)
				}
				continue
			}
			kept = append(kept, r)
		}
	}
	seq.Content = kept
	return conflicts, nil
}
func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	src := fs.String("config", "loupe.yaml", "current project YAML")
	latest := fs.String("generated", "", "fresh full generate output")
	base := fs.String("base", "", "previous generator output (also supports legacy unmarked routes)")
	out := fs.String("out", "", "write merged proposal to a new file")
	address := fs.String("url", "", "regenerate against this application (defaults to config URL)")
	manifestURL := fs.String("manifest", "", "explicit live manifest URL")
	writes := fs.Bool("include-action-success", false, "include declared writable scenarios when regenerating")
	prune := fs.Bool("prune", false, "remove unchanged generated routes absent from a complete regeneration")
	check := fs.Bool("check", false, "exit nonzero if the proposal changes the config")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *latest == "" {
		dir, e := os.MkdirTemp("", "loupe-sync-*")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		*latest = filepath.Join(dir, "generated.yaml")
		gen := []string{"--config", *src, "--out", *latest}
		if *address != "" {
			gen = append(gen, "--url", *address)
		}
		if *manifestURL != "" {
			gen = append(gen, "--manifest", *manifestURL)
		}
		if *writes {
			gen = append(gen, "--include-action-success")
		}
		if e := runGenerate(gen); e != nil {
			return e
		}
	}
	root, e := readDoc(*src)
	if e != nil {
		return e
	}
	fresh, e := readDoc(*latest)
	if e != nil {
		return e
	}
	var prev *yaml.Node
	if *base != "" {
		prev, e = readDoc(*base)
		if e != nil {
			return e
		}
	}
	before, e := yaml.Marshal(root)
	if e != nil {
		return e
	}
	conflicts, e := mergeGenerated(root, fresh, prev, *prune)
	if e != nil {
		return e
	}
	after, e := yaml.Marshal(root)
	if e != nil {
		return e
	}
	changed := !bytes.Equal(before, after)
	if changed {
		dir, e := os.MkdirTemp("", "loupe-diff-*")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		a, b := filepath.Join(dir, "current"), filepath.Join(dir, "proposed")
		if e = os.WriteFile(a, before, 0600); e != nil {
			return e
		}
		if e = os.WriteFile(b, after, 0600); e != nil {
			return e
		}
		cmd := exec.Command("diff", "-u", "-L", *src, "-L", "proposed", a, b)
		cmd.Stdout = os.Stdout
		e = cmd.Run()
		var exit *exec.ExitError
		if e != nil && !(errors.As(e, &exit) && exit.ExitCode() == 1) {
			return e
		}
	}
	if *out != "" {
		if err := freshFile(*out, after); err != nil {
			return err
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("preserved conflicting hand edits: %s", strings.Join(conflicts, ", "))
	}
	if *check && changed {
		return errors.New("generated scenarios changed")
	}
	return nil
}
