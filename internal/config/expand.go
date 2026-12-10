package config

import "regexp"

// envRef matches what a config file may use to read the environment: ${NAME}, plus $$ for a literal dollar sign.
var envRef = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv replaces ${NAME} with mapping(NAME) and $$ with $. Any other $ stays as written: configs carry JavaScript
// (eval steps, looks.spa.detect, looks.modals.none_state) where `$wire` or `$('…')` is code, and os.Expand used to turn
// `component.$wire` into `component.` without a word.
func expandEnv(s string, mapping func(string) string) string {
	return envRef.ReplaceAllStringFunc(s, func(m string) string {
		if m == "$$" {
			return "$"
		}
		return mapping(m[2 : len(m)-1])
	})
}
