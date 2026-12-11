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
			"Run Loupe over the app (screenshots, layout/looks/editing checks, your scenarios) and return a short summary with the report and contact sheet paths. The summary counts the scenarios of loupe.yaml (scenarios: N ran). detail \"failed\" adds the findings of FAIL/WARN shots (10 lines each); detail \"scenarios\" lists every scenario with its result (60 lines at most).",
			props{
				"config":      configProp,
				"url":         str("Base URL to inspect (instead of a config)"),
				"routes":      str("Comma-separated routes to check instead of auto-discovery (also accepts an array)"),
				"probe":       flag("Also probe editable canvases and grids (changes the page)"),
				"detail":      str(`"failed" to list the findings of FAIL and WARN shots, "scenarios" to list each scenario and its result`),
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
			"One page as a scenario author needs it: fields (name, label, type, required, limits, current value, short stable selector; a label shared by several controls is marked with its place, for the nth key), buttons, editable surfaces, the first rows of its table and its existing scenarios. At most 4 KB; the reply says how to page through the rest. steps (same format as loupe_try) are run on the route first and the page is read where they stop: use it for a wizard's later step, an open filter or a row you just added. If a step fails, the reason is returned instead.",
			props{
				"config":  configProp,
				"url":     str("Base URL (instead of a config)"),
				"route":   str("Path of the page, for example /shop/products/create"),
				"section": str(`"fields", "buttons" or "table" to list only that part (fields and buttons from offset)`),
				"offset":  props{"type": "integer", "description": "First entry to show with section"},
				"steps":   stepsProp,
			}, "route"),
		tool("loupe_steps",
			"Cheat sheet of the step actions you can use in a scenario and the keys each takes (name an element with selector, label or text; there is no target key). Default: the everyday group (basic). group lists another group of actions; action explains one action with an example.",
			props{
				"group":  str(`basic (default: typing, clicking, waiting, everyday assertions), forms (remembered values, outputs, cleanup), records (record lists, order, attachments), network (slow/blocked/held requests), history (back, reload, scroll, second tab)`),
				"action": str("One action to describe in detail, for example select"),
			}),
		tool("loupe_try",
			"Run one scenario once without saving it. Returns PASS, or the failing step with the reason, the last screenshot path and the page's JS exceptions and HTTP errors. A PASS also tells where the page ended (url when it left the route, title, notifications on screen, table row count); the read action reports a value (\"read 3: 10\"), a selector's match count or the buttons containing a text without checking anything. To look at a state you reached (second wizard step, open dropdown), call loupe_inspect with the same route and steps. A wrong action or missing key is reported before anything runs. The steps really act on the app: a submit or click creates, changes or deletes real data; set read_only: true in the config to block writes. A label or text that matches several elements fails the step.",
			props{
				"config": configProp,
				"url":    str("Base URL (instead of a config)"),
				"route":  str("Path of the page the steps start on"),
				"steps":  stepsProp,
				"name":   str("Optional scenario name"),
			}, "route", "steps"),
		tool("loupe_save",
			"Add a scenario to the routes: list of loupe.yaml. Existing content, comments and order are kept; a scenario with the same route and name is replaced. run:true runs it first (it really acts on the app, so a submit writes data; read_only: true in the config blocks writes) and saves only a PASS. Creates loupe.yaml when it does not exist (url required then).",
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
