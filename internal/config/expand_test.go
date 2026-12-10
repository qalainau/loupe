package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpandEnvKeepsBareDollarCode(t *testing.T) {
	look := func(k string) string { return map[string]string{"TOKEN": "abc"}[k] }
	got := expandEnv(`a ${TOKEN} component.$wire $('x') $$ ${MISSING}`, look)
	want := `a abc component.$wire $('x') $ `
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLoadAndValidateKeepLivewireJS(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loupe.yaml")
	body := "url: http://127.0.0.1:1\nlooks:\n  spa:\n    detect: \"typeof window.Livewire?.navigate === 'function'\"\n    navigate: 'Livewire.navigate({url})'\n  modals:\n    param: action\n    scope: .fi-modal-window\n    none_state: \"(window.Livewire?.all?.() ?? []).some((c) => c.$wire.hasDefaultActionMounted === true)\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if ns := cfg.Looks.Modals.NoneState; !strings.Contains(ns, "c.$wire.hasDefaultActionMounted") {
		t.Fatalf("none_state lost its $wire: %q", ns)
	}
	if _, err := Validate(path); err != nil {
		t.Fatalf("validate reported %v for JavaScript that uses $wire", err)
	}
}
