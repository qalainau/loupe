package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateNestedConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loupe.yaml")
	raw := "targets:\n  - url: ${SITE}\n    moblie: true\n    routes:\n      - path: /\n        steps: [{action: clik}]\n    headers: {Authorization: '${LOUPE_TEST_UNSET}'}\n"
	if err := os.WriteFile(filepath.Join(dir, ".env.loupe"), []byte("SITE=http://localhost\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Validate(path)
	for _, needle := range []string{"moblie", "targets[0].routes[0].steps[0].action", "line 7: environment variable LOUPE_TEST_UNSET"} {
		if err == nil || !strings.Contains(err.Error(), needle) {
			t.Fatalf("missing %q: %v", needle, err)
		}
	}
	good := strings.NewReplacer("moblie", "mobile", "clik", "right_click", "${LOUPE_TEST_UNSET}", "test").Replace(raw)
	if err := os.WriteFile(path, []byte(good), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(path); err != nil {
		t.Fatal(err)
	}
}

func TestValidateLooksStepsAndRecolorList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loupe.yaml")
	write := func(raw string) {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	good := "url: http://localhost\nlooks:\n  contrast:\n    recolor:\n      - {name: amber, vars: {--primary-600: '#d97706'}}\n      - {name: yellow, vars: {--primary-600: '#ca8a04'}}\nroutes:\n  - path: /\n    steps:\n      - {action: click, selector: .b}\n      - {action: looks, name: opened, colors: [as-is, dark], covered: false}\n"
	write(good)
	if _, err := Validate(path); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil || len(cfg.Looks.Contrast.Recolor) != 2 {
		t.Fatalf("%v %+v", err, cfg)
	}
	write(strings.Replace(good, "{action: looks, name: opened, colors: [as-is, dark], covered: false}", "{action: looks}\n      - {action: looks, name: a}\n      - {action: looks, name: a}", 1))
	_, err = Validate(path)
	for _, needle := range []string{"steps[1]: looks step needs a name", "steps[3]: looks step name \"a\" is used twice"} {
		if err == nil || !strings.Contains(err.Error(), needle) {
			t.Fatalf("missing %q: %v", needle, err)
		}
	}
}
