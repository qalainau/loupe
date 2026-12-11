package mcp

type props = map[string]any

func str(desc string) props  { return props{"type": "string", "description": desc} }
func flag(desc string) props { return props{"type": "boolean", "description": desc} }

var configProp = str("Path to loupe.yaml (default: the loupe.yaml in the current folder)")

var stepsProp = props{
	"description": "The steps: a YAML list as a string, or a JSON array of objects, each with action: and the keys that action needs (see loupe_steps)",
	"oneOf":       []props{{"type": "string"}, {"type": "array", "items": props{"type": "object"}}},
}

func tool(name, desc string, properties props, required ...string) props {
	schema := props{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return props{"name": name, "description": desc, "inputSchema": schema}
}

func toolList() []props {
	return []props{
		tool("loupe_check",
			"Run Loupe over the app (screenshots, layout/looks/editing checks, your scenarios) and return a short summary with the report and contact sheet paths. detail \"failed\" adds the findings of FAIL/WARN shots (10 lines each).",
			props{
				"config":      configProp,
				"url":         str("Base URL to inspect (instead of a config)"),
				"routes":      str("Comma-separated routes to check instead of auto-discovery (also accepts an array)"),
				"probe":       flag("Also probe editable canvases and grids (changes the page)"),
				"detail":      str(`"failed" to list the findings of FAIL and WARN shots`),
				"out_dir":     str("Output directory (default .loupe/latest)"),
				"cmd":         str("Optional local command to start the app before capture"),
				"resource":    str("Optional resource slug to inspect"),
				"auto_inputs": flag("Run isolated automatic input checks (default true)"),
				"dark":        flag("Include dark mode variant"),
				"mobile":      flag("Include mobile viewport variant"),
				"rtl":         flag("Include RTL variant"),
				"login_url":   str("Optional login URL"),
				"email":       str("Optional login email"),
				"password":    str("Optional login password"),
				"concurrency": props{"type": "integer", "description": "Parallel tabs (default 8)"},
			}),
		tool("loupe_overview",
			"Map of the app: one line per page with its form fields, actions, editable surfaces and existing scenarios. Start here before writing a scenario.",
			props{
				"config": configProp,
				"url":    str("Base URL (instead of a config)"),
				"limit":  props{"type": "integer", "description": "Most pages to open (default 60)"},
			}),
		tool("loupe_inspect",
			"One page as a scenario author needs it: fields (name, label, type, required, limits, short stable selector), buttons, editable surfaces and its existing scenarios. At most 4 KB; the reply says how to page through the rest.",
			props{
				"config":  configProp,
				"url":     str("Base URL (instead of a config)"),
				"route":   str("Path of the page, for example /shop/products/create"),
				"section": str(`"fields" or "buttons" to list only that part, from offset`),
				"offset":  props{"type": "integer", "description": "First entry to show with section"},
			}, "route"),
		tool("loupe_steps",
			"Cheat sheet of the step actions you can use in a scenario and the keys each needs.",
			props{}),
		tool("loupe_try",
			"Run one scenario once without saving it. Returns PASS, or the failing step with the reason, the last screenshot path and the page's JS exceptions and HTTP errors. A wrong action or missing key is reported before anything runs.",
			props{
				"config": configProp,
				"url":    str("Base URL (instead of a config)"),
				"route":  str("Path of the page the steps start on"),
				"steps":  stepsProp,
				"name":   str("Optional scenario name"),
			}, "route", "steps"),
		tool("loupe_save",
			"Add a scenario to the routes: list of loupe.yaml. Existing content, comments and order are kept; a scenario with the same route and name is replaced. run:true runs it first and saves only a PASS. Creates loupe.yaml when it does not exist (url required then).",
			props{
				"config": configProp,
				"url":    str("Base URL, needed only to create a new loupe.yaml or to run without one"),
				"route":  str("Path of the page the steps start on"),
				"name":   str("Scenario name (a short slug)"),
				"steps":  stepsProp,
				"run":    flag("Run the scenario first and save it only when it passes"),
			}, "route", "name", "steps"),
		tool("loupe_diff",
			"Compare baseline and current Loupe capture directories; returns the changed shots (largest first) and the diff contact sheet path.",
			props{
				"baseline_dir":  str("Path to baseline screenshot directory"),
				"current_dir":   str("Path to current screenshot directory"),
				"out_dir":       str("Output directory for diff images"),
				"threshold_pct": props{"type": "number", "description": "Pixel diff percent threshold (default 0.05)"},
			}, "baseline_dir", "current_dir"),
	}
}
