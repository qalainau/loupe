package config

import "testing"

// The shipped looks example must keep parsing into the typed looks sections.
func TestExampleLooksYamlParses(t *testing.T) {
	cfg, _, err := Load("../../testdata/examples/looks.yaml")
	if err != nil || cfg == nil || cfg.Looks == nil || cfg.Looks.Contrast == nil || len(cfg.Looks.Contrast.Recolor) != 2 || cfg.Looks.Contrast.Recolor[0].Name != "amber" || cfg.Looks.Modals.Discover == "" || cfg.Looks.SPA.Navigate == "" {
		t.Fatalf("%v %+v", err, cfg)
	}
}
