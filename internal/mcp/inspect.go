package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
)

const (
	inspectMaxBytes = 4096
	defaultLimit    = 60
)

// InspectArgs are the arguments of loupe_inspect.
type InspectArgs struct {
	Config  string `json:"config"`
	URL     string `json:"url"`
	Route   string `json:"route"`
	Section string `json:"section"` // "", "fields", "buttons" or "table"
	Offset  int    `json:"offset"`
	// Steps, when given, are run on the route first and the page is read where they leave it.
	Steps json.RawMessage `json:"steps"`
}

// OverviewArgs are the arguments of loupe_overview.
type OverviewArgs struct {
	Config string `json:"config"`
	URL    string `json:"url"`
	Limit  int    `json:"limit"`
}

// InspectText describes what one page offers to a scenario, in at most 4 KB.
func InspectText(ctx context.Context, a InspectArgs) (string, error) {
	if err := checkRoute(a.Route); err != nil {
		return "", err
	}
	if a.Section != "" && a.Section != "fields" && a.Section != "buttons" && a.Section != "table" {
		return "", fmt.Errorf(`section must be "fields", "buttons" or "table"`)
	}
	t, err := loadTarget(a.Config, a.URL)
	if err != nil {
		return "", err
	}
	if raw := strings.TrimSpace(string(a.Steps)); raw != "" && raw != "null" && raw != "[]" {
		return inspectAfterSteps(ctx, t, a)
	}
	sess, err := audit.OpenSession(ctx, t.opts)
	if err != nil {
		return "", err
	}
	defer sess.Close()
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	page, err := sess.Inspect(pctx, a.Route)
	if err != nil {
		return "", err
	}
	return renderInspect(page, scenarioNames(t.cfg, sess, page.Requested), a.Section, a.Offset), nil
}

// inspectAfterSteps opens the route, runs the steps and reads the page where they stop (a wizard's second step, an
// open filter, a row that was just added). A step that fails is reported instead.
func inspectAfterSteps(ctx context.Context, t *target, a InspectArgs) (string, error) {
	steps, err := validateScenario(a.Route, a.Steps)
	if err != nil {
		return "", err
	}
	rep, err := runOnce(ctx, t, a.Route, "inspect", steps, func(o *audit.Options) { o.CaptureInspect = true })
	if err != nil {
		return "", err
	}
	if len(rep.Shots) == 0 {
		return describeTry(rep, "inspect", a.Route), nil
	}
	shot := rep.Shots[0]
	if line, snap := firstFailure(shot); line != "" {
		out := "steps did not get through, so nothing was inspected\n" + line
		if snap != "" {
			out += "\nscreenshot: " + snap
		}
		return out, nil
	}
	if shot.Inspected == nil {
		return "", fmt.Errorf("could not read the page after the steps")
	}
	page := shot.Inspected
	page.Requested = a.Route
	page.AfterSteps = len(steps)
	return renderInspect(page, nil, a.Section, a.Offset), nil
}

func fieldLine(f audit.InspectField) string {
	label := dash(f.Label)
	if f.LabelShared {
		if f.LabelNth > 0 && f.LabelCount > 1 {
			label += fmt.Sprintf(" (%d of %d; add \"nth\": %d)", f.LabelNth, f.LabelCount, f.LabelNth)
		} else {
			label += " (label is not unique)"
		}
	}
	return strings.Join([]string{dash(f.Name), label, f.Type, yesNo(f.Required), dash(strings.Join(f.Constraints, ", ")), dash(f.Value), f.Selector}, " | ")
}

// tableText is the table of a list page: the headers and the first rows, in at most max bytes.
func tableText(t *audit.InspectTable, max int) string {
	if t == nil || len(t.Headers) == 0 && len(t.Rows) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "table (%d rows on the page): %s\n", t.Total, strings.Join(t.Headers, " | "))
	for i, row := range t.Rows {
		line := fmt.Sprintf("  row %d: %s\n", i+1, strings.Join(row, " | "))
		if b.Len()+len(line) > max {
			break
		}
		b.WriteString(line)
	}
	out := b.String()
	if len(out) > max {
		out = strings.ToValidUTF8(out[:max-2], "") + "\n"
	}
	return out
}

func buttonLine(b audit.InspectButton) string {
	return strings.Join([]string{b.Label, b.Kind, b.Selector}, " | ")
}

func dash(s string) string {
	s = oneLine(s)
	if s == "" {
		return "-"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// renderInspect keeps the reply within inspectMaxBytes: each list is cut after its first entries, and the cut says
// how to ask for the rest.
func renderInspect(p *audit.PageInspect, scenarios []string, section string, offset int) string {
	var head, tail strings.Builder
	fmt.Fprintf(&head, "%s  %q\n", p.Requested, truncate(oneLine(p.Title), 60))
	switch {
	case p.AfterSteps > 0:
		fmt.Fprintf(&head, "state after %d steps, now on %s\n", p.AfterSteps, p.Final)
	case p.Final != "" && trimSlash(pathOnly(p.Final)) != trimSlash(pathOnly(p.Requested)):
		fmt.Fprintf(&head, "note: the page ended on %s (redirected; not signed in?)\n", p.Final)
	}
	if section == "" {
		if len(p.Surfaces) == 0 {
			tail.WriteString("editable surfaces: 0\n")
		} else {
			var parts []string
			for _, s := range p.Surfaces {
				parts = append(parts, fmt.Sprintf("%d %s %dx%d", s.Count, s.Kind, s.W, s.H))
			}
			tail.WriteString("editable surfaces: " + strings.Join(parts, ", ") + "\n")
		}
		if p.AfterSteps == 0 {
			tail.WriteString("scenarios on this route: ")
			if len(scenarios) == 0 {
				tail.WriteString("none\n")
			} else {
				shown := scenarios
				if len(shown) > 12 {
					shown = shown[:12]
				}
				tail.WriteString(strings.Join(shown, ", "))
				if len(scenarios) > len(shown) {
					fmt.Fprintf(&tail, " (+%d more)", len(scenarios)-len(shown))
				}
				tail.WriteString("\n")
			}

		}
	}
	if p.Unstable > 0 {
		fmt.Fprintf(&tail, "%d controls without a stable selector were left out", p.Unstable)
		if len(p.UnstableItems) > 0 {
			tail.WriteString(": " + strings.Join(p.UnstableItems, ", "))
			if p.Unstable > len(p.UnstableItems) {
				fmt.Fprintf(&tail, ", +%d more", p.Unstable-len(p.UnstableItems))
			}
		}
		tail.WriteString("\n")
	}
	tableMax := 700
	if section == "table" {
		tableMax = 1800
	}
	if section == "" || section == "table" {
		tail.WriteString(tableText(p.Table, tableMax))
	}

	fieldRows := make([]string, len(p.Fields))
	for i, f := range p.Fields {
		fieldRows[i] = fieldLine(f)
	}
	buttonRows := make([]string, len(p.Buttons))
	for i, b := range p.Buttons {
		buttonRows[i] = buttonLine(b)
	}
	fieldsHead := fmt.Sprintf("fields (%d)  name | label | type | required | constraints | value | selector (label=X nth=N means the step keys label: X, nth: N)\n", len(p.Fields))
	buttonsHead := fmt.Sprintf("buttons (%d)  label | kind | selector (text=X means the step key text: X)\n", len(p.Buttons))

	var body strings.Builder
	switch section {
	case "table":
		if p.Table == nil {
			body.WriteString("no table on this page\n")
		}
	case "fields":
		budget := inspectMaxBytes - head.Len() - tail.Len() - len(fieldsHead) - 160
		body.WriteString(fieldsHead)
		body.WriteString(window("fields", "fields", fieldRows, offset, budget))
	case "buttons":
		budget := inspectMaxBytes - head.Len() - tail.Len() - len(buttonsHead) - 160
		body.WriteString(buttonsHead)
		body.WriteString(window("buttons", "buttons", buttonRows, offset, budget))
	default:
		avail := inspectMaxBytes - head.Len() - tail.Len() - len(fieldsHead) - len(buttonsHead) - 2*160
		// Buttons first take what they need up to a third of the room; the fields get the rest.
		buttonBudget := min(avail/3, rowsSize(buttonRows))
		fieldBudget := avail - buttonBudget
		if used := rowsSize(buttonRows); used < avail/3 {
			fieldBudget = avail - used
		}
		body.WriteString(fieldsHead)
		body.WriteString(window("fields", "fields", fieldRows, 0, fieldBudget))
		body.WriteString(buttonsHead)
		body.WriteString(window("buttons", "buttons", buttonRows, 0, buttonBudget))
	}
	out := head.String() + body.String() + tail.String()
	if len(out) > inspectMaxBytes {
		out = strings.ToValidUTF8(out[:inspectMaxBytes-1], "") + "\n"
	}
	return out
}

func rowsSize(rows []string) int {
	n := 0
	for _, r := range rows {
		n += len(r) + 1
	}
	return n
}

// window prints the rows from offset on while they fit in budget bytes, then says how to get the rest.
func window(noun, section string, rows []string, offset, budget int) string {
	if offset < 0 || offset > len(rows) {
		offset = 0
	}
	var b strings.Builder
	i := offset
	for ; i < len(rows); i++ {
		if i > offset && b.Len()+len(rows[i])+1 > budget {
			break
		}
		b.WriteString(rows[i] + "\n")
	}
	if i < len(rows) {
		fmt.Fprintf(&b, "+%d more %s (pass \"section\":%q,\"offset\":%d to see them)\n", len(rows)-i, noun, section, i)
	}
	return b.String()
}

func pathOnly(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		return p[:i]
	}
	return p
}

func trimSlash(p string) string {
	if p == "/" {
		return p
	}
	return strings.TrimRight(p, "/")
}

// scenarioNames lists the scenarios of loupe.yaml that run on route.
func scenarioNames(cfg *config.File, sess *audit.Session, route string) []string {
	if cfg == nil {
		return nil
	}
	var names []string
	for _, r := range cfg.Routes {
		if samePath(sess.RoutePath(routeURL(sess.BaseURL(), r.Path)), route) {
			n := r.Name
			if n == "" {
				n = strings.Trim(r.Path, "/")
			}
			names = append(names, n)
		}
	}
	return names
}

func routeURL(base, route string) string {
	if strings.HasPrefix(route, "http://") || strings.HasPrefix(route, "https://") {
		return route
	}
	u, err := url.Parse(base)
	if err != nil {
		return base + route
	}
	prefix := strings.TrimRight(u.Path, "/")
	if prefix != "" && (route == prefix || strings.HasPrefix(route, prefix+"/")) {
		return u.Scheme + "://" + u.Host + route
	}
	return strings.TrimRight(base, "/") + route
}

func samePath(a, b string) bool {
	return trimSlash(pathOnly(a)) == trimSlash(pathOnly(b))
}

// OverviewText maps the whole app, one line per page.
func OverviewText(ctx context.Context, a OverviewArgs) (string, error) {
	limit := a.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	t, err := loadTarget(a.Config, a.URL)
	if err != nil {
		return "", err
	}
	sess, err := audit.OpenSession(ctx, t.opts)
	if err != nil {
		return "", err
	}
	defer sess.Close()
	routes, home, err := sess.DiscoverRoutes(ctx)
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	for _, r := range routes {
		seen[trimSlash(pathOnly(r))] = true
		seen[recordID.ReplaceAllString(trimSlash(pathOnly(r)), "/*$1")] = true
	}
	if t.cfg != nil {
		for _, r := range t.cfg.Routes {
			p := sess.RoutePath(routeURL(sess.BaseURL(), r.Path))
			if r.Path != "" && !seen[trimSlash(pathOnly(p))] {
				seen[trimSlash(pathOnly(p))] = true
				routes = append(routes, p)
			}
		}
	}
	truncated := 0
	if len(routes) > limit {
		truncated = len(routes) - limit
		routes = routes[:limit]
	}
	pages := make([]*audit.PageInspect, len(routes))
	errs := make([]error, len(routes))
	pages[0] = home
	if len(routes) > 1 {
		rest, restErrs := sess.InspectMany(ctx, routes[1:], 6)
		copy(pages[1:], rest)
		copy(errs[1:], restErrs)
	}
	// Create and edit pages linked from the pages found so far.
	type derived struct {
		parent int
		route  string
	}
	var extra []derived
	for i, p := range pages {
		if p == nil {
			continue
		}
		for _, link := range append(append([]string{}, p.Create...), p.Edit...) {
			key := recordID.ReplaceAllString(trimSlash(pathOnly(link)), "/*$1")
			if !seen[trimSlash(pathOnly(link))] && !seen[key] && len(routes)+len(extra) < limit {
				seen[trimSlash(pathOnly(link))], seen[key] = true, true
				extra = append(extra, derived{i, link})
			}
		}
	}
	var extraRoutes []string
	for _, d := range extra {
		extraRoutes = append(extraRoutes, d.route)
	}
	extraPages, extraErrs := sess.InspectMany(ctx, extraRoutes, 6)

	type row struct {
		route string
		page  *audit.PageInspect
		err   error
	}
	var rows []row
	for i, r := range routes {
		rows = append(rows, row{r, pages[i], errs[i]})
		for j, d := range extra {
			if d.parent == i {
				rows = append(rows, row{d.route, extraPages[j], extraErrs[j]})
			}
		}
	}

	counts := map[string]int{}
	if t.cfg != nil {
		for _, r := range t.cfg.Routes {
			counts[trimSlash(pathOnly(sess.RoutePath(routeURL(sess.BaseURL(), r.Path))))]++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %d routes\n", sess.BaseURL(), len(rows))
	for _, r := range rows {
		b.WriteString(overviewLine(r.route, r.page, r.err, counts[trimSlash(pathOnly(r.route))]) + "\n")
	}
	if truncated > 0 {
		fmt.Fprintf(&b, "+%d more routes not opened (limit %d; pass \"limit\" to raise it)\n", truncated, limit)
	}
	return b.String(), nil
}

// recordID matches a numeric or uuid-like record segment, so that /posts/1/edit and /posts/2/edit count as one page.
var recordID = regexp.MustCompile(`/(?:\d+|[0-9a-f]{8}-[0-9a-f-]{27})(/|$)`)

func overviewLine(route string, p *audit.PageInspect, err error, scenarios int) string {
	if err != nil {
		return route + "  error: " + truncate(oneLine(err.Error()), 80)
	}
	if p == nil {
		return route
	}
	parts := []string{route}
	if n := len(p.Fields); n > 0 {
		req := 0
		for _, f := range p.Fields {
			if f.Required {
				req++
			}
		}
		parts = append(parts, fmt.Sprintf("form: %d fields (%d required)", n, req))
	}
	actions := 0
	for _, b := range p.Buttons {
		if b.Kind != "link" {
			actions++
		}
	}
	if actions > 0 {
		parts = append(parts, fmt.Sprintf("actions: %d", actions))
	}
	surfaces := 0
	for _, s := range p.Surfaces {
		surfaces += s.Count
	}
	if surfaces > 0 {
		parts = append(parts, fmt.Sprintf("editable surfaces: %d", surfaces))
	}
	if scenarios > 0 {
		parts = append(parts, fmt.Sprintf("scenarios: %d", scenarios))
	}
	if p.Final != "" && trimSlash(pathOnly(p.Final)) != trimSlash(pathOnly(route)) {
		parts = append(parts, "-> "+p.Final)
	}
	return strings.Join(parts, "  ")
}
