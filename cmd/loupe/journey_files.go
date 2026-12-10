package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func readDoc(path string) (*yaml.Node, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d yaml.Node
	if err = yaml.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if len(d.Content) != 1 || d.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("expected a YAML mapping")
	}
	return d.Content[0], nil
}
func setKey(n *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content[i+1] = value
			return
		}
	}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, value)
}
func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
func freshFile(path string, raw []byte) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(raw)
	e = errors.Join(e, f.Close())
	if e != nil {
		os.Remove(path)
	}
	return e
}
func saveJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return freshFile(path, append(b, '\n'))
}
func newDir(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.Mkdir(path, 0700)
}
func readJSON(path string, to any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, to)
}
func namedRoutes(root *yaml.Node) (map[string]*yaml.Node, error) {
	seq := mappingValue(root, "routes")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return nil, errors.New("expected a routes list")
	}
	out := map[string]*yaml.Node{}
	for _, r := range seq.Content {
		n := mappingValue(r, "name")
		if n == nil || n.Value == "" || out[n.Value] != nil {
			return nil, fmt.Errorf("missing or duplicate route name")
		}
		out[n.Value] = r
	}
	return out, nil
}
