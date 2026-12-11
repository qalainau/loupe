package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
)

func bigPage(fields, buttons int) *audit.PageInspect {
	p := &audit.PageInspect{Requested: "/shop/products/create", Final: "/shop/products/create", Title: strings.Repeat("T", 200), Unstable: 3}
	for i := 0; i < fields; i++ {
		p.Fields = append(p.Fields, audit.InspectField{
			Name: fmt.Sprintf("form.some_quite_long_field_name_%d", i), Label: strings.Repeat("L", 60), Type: "text", Required: i%2 == 0,
			Constraints: []string{"maxlength=255", "min=0", "step=any", "pattern=" + strings.Repeat("p", 30)}, Selector: fmt.Sprintf(`[id="form.some_quite_long_field_name_%d"]`, i),
		})
	}
	for i := 0; i < buttons; i++ {
		p.Buttons = append(p.Buttons, audit.InspectButton{Label: strings.Repeat("B", 40), Kind: "opens dialog", Selector: fmt.Sprintf(`[wire\:click="mountAction('action_%d')"]`, i)})
	}
	p.Surfaces = []audit.InspectSurface{{Kind: "canvas", Count: 2, W: 800, H: 400}, {Kind: "grid", Count: 1, W: 900, H: 300}}
	return p
}

func TestInspectReplyStaysWithinFourKilobytes(t *testing.T) {
	var many []string
	for i := 0; i < 80; i++ {
		many = append(many, fmt.Sprintf("scenario-with-a-long-name-%d", i))
	}
	for _, c := range []struct{ fields, buttons int }{{0, 0}, {5, 2}, {14, 4}, {60, 30}, {400, 200}, {1, 300}} {
		p := bigPage(c.fields, c.buttons)
		for _, section := range []string{"", "fields", "buttons"} {
			text := renderInspect(p, many, section, 0)
			if len(text) > inspectMaxBytes {
				t.Errorf("%d fields, %d buttons, section %q: %d bytes", c.fields, c.buttons, section, len(text))
			}
		}
	}
	text := renderInspect(bigPage(400, 200), nil, "", 0)
	if !strings.Contains(text, `more fields (pass "section":"fields","offset":`) || !strings.Contains(text, `more buttons (pass "section":"buttons","offset":`) {
		t.Fatalf("a cut list must say how to get the rest:\n%s", text)
	}
	if !strings.Contains(text, "3 controls without a stable selector were left out") {
		t.Fatal(text)
	}
}

func TestOverviewFiftyRoutesFitIn3KB(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50; i++ {
		p := &audit.PageInspect{}
		switch i % 3 {
		case 0: // create page
			for j := 0; j < 14; j++ {
				p.Fields = append(p.Fields, audit.InspectField{Required: j < 3})
			}
			p.Buttons = []audit.InspectButton{{Kind: "submit"}, {Kind: "unknown"}}
		case 1: // index page
			p.Buttons = []audit.InspectButton{{Kind: "link"}, {Kind: "unknown"}, {Kind: "opens dialog"}}
		}
		b.WriteString(overviewLine(fmt.Sprintf("/admin/resource-%d/create", i), p, nil, i%2) + "\n")
	}
	if b.Len() > 3072 {
		t.Fatalf("%d bytes for 50 lines", b.Len())
	}
	if want := "/admin/resource-0/create  form: 14 fields (3 required)  actions: 2  scenarios: 0"; strings.Contains(b.String(), want) {
		t.Fatalf("a count of zero should not be printed")
	}
	line := overviewLine("/shop/products/create", &audit.PageInspect{
		Fields:   append(make([]audit.InspectField, 11), audit.InspectField{Required: true}, audit.InspectField{Required: true}, audit.InspectField{Required: true}),
		Buttons:  []audit.InspectButton{{Kind: "submit"}, {Kind: "opens dialog"}},
		Surfaces: []audit.InspectSurface{{Kind: "canvas", Count: 1}},
	}, nil, 1)
	if line != "/shop/products/create  form: 14 fields (3 required)  actions: 2  editable surfaces: 1  scenarios: 1" {
		t.Fatal(line)
	}
}
