package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

func TestDiscoverConditionalField(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<h1>Shipping options and delivery reference</h1><input type="checkbox" id="expedite"><input id="reference" hidden><script>expedite.onchange=()=>reference.hidden=!expedite.checked</script>`)
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, err := DiscoverForm(ctx, s.URL, Options{}, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	graph := r.Form.Exploration
	if len(graph.Paths["#reference"]) != 1 || graph.Tried != 4 {
		t.Fatalf("unexpected exploration %+v", graph)
	}
	for _, flow := range graph.Scenarios {
		for _, step := range flow.Steps {
			if step.Selector == "#reference" && step.Action == "wait_visible" {
				return
			}
		}
	}
	t.Fatal("no conditional visibility assertion")
}
