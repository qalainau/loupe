package audit

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// A pair of response-stage events proves delivery order independently of UI text.
type responseGate struct {
	status, latestStatus                                                int
	record                                                              bool
	path, latestPath, method, origin, id, oldNetworkID, latestNetworkID string
	ready                                                               chan struct{}
	oldDone, latestDone                                                 chan string
}

func (g *responseGate) matches(path, method, raw string) bool {
	u, err := url.Parse(raw)
	return path != "" && err == nil && g.origin == u.Scheme+"://"+u.Host && u.RequestURI() == path && strings.EqualFold(g.method, method)
}
func (n *networkInterceptor) finished(id, reason string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if g := n.gate; g != nil {
		var done chan string
		switch id {
		case g.oldNetworkID:
			done = g.oldDone
		case g.latestNetworkID:
			done = g.latestDone
		}
		select {
		case done <- reason:
		default:
		}
	}
}
func waitDelivery(ctx context.Context, done chan string, description string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(4 * time.Second):
		return fmt.Errorf("%s did not complete", description)
	case reason := <-done:
		if reason != "" {
			return fmt.Errorf("%s failed: %s", description, reason)
		}
		return nil
	}
}
func (n *networkInterceptor) responseStep(ctx context.Context, cl *cdp.Client, st manifest.Step) error {
	n.mu.Lock()
	g := n.gate
	losing := n.loss != nil
	n.mu.Unlock()
	if st.Action == "hold_response" || st.Action == "hold_record_response" {
		if g != nil || losing || st.Request == nil || !strings.HasPrefix(st.Request.Path, "/") || (st.Value != "" && (!strings.HasPrefix(st.Value, "/") || st.Value == st.Request.Path && st.Action != "hold_record_response")) {
			return fmt.Errorf("hold_response needs distinct exact request paths and a free gate")
		}
		g = &responseGate{record: st.Action == "hold_record_response", path: st.Request.Path, latestPath: st.Value, method: st.Request.Method, ready: make(chan struct{}), oldDone: make(chan string, 1), latestDone: make(chan string, 1)}
		if g.method == "" {
			g.method = "GET"
		}
		if err := readJS(ctx, cl, "location.origin", &g.origin); err != nil {
			return err
		}
		n.mu.Lock()
		n.gate = g
		n.enabled = true
		n.mu.Unlock()
		_, err := cl.Call(ctx, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": "*", "requestStage": "Request"}, {"urlPattern": "*", "requestStage": "Response"}}})
		return err
	}
	if g == nil {
		return fmt.Errorf("missing hold_response")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(4 * time.Second):
		return fmt.Errorf("matching response was never held")
	case <-g.ready:
	}
	if st.Action == "wait_held" {
		return nil
	}
	if st.Action == "assert_response_status" {
		want, e := strconv.Atoi(st.Value)
		if st.Value == "2xx" {
			if g.status < 200 || g.status >= 300 {
				return fmt.Errorf("expected successful response, got HTTP %d", g.status)
			}
		} else if e != nil || want != g.status {
			return fmt.Errorf("expected HTTP %s, got %d", st.Value, g.status)
		}
		if g.status >= 400 {
			n.mu.Lock()
			if n.expectedResponses == nil {
				n.expectedResponses = map[string]bool{}
			}
			n.expectedResponses[g.oldNetworkID] = true
			n.mu.Unlock()
		}
	} else if g.record && (g.status < 200 || g.status >= 300) {
		return fmt.Errorf("expected successful held response, got HTTP %d", g.status)
	}
	if g.latestPath != "" {
		if err := waitDelivery(ctx, g.latestDone, "newer response"); err != nil {
			return err
		}
		if g.record && (g.latestStatus < 200 || g.latestStatus >= 300) {
			return fmt.Errorf("replacement received HTTP %d", g.latestStatus)
		}
	}
	_, err := cl.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": g.id})
	// An application may correctly abort the old fetch after issuing a newer one.
	select {
	case reason := <-g.oldDone:
		if reason == "canceled" {
			err = nil
		} else if reason != "" {
			err = fmt.Errorf("older response failed: %s", reason)
		}
	default:
		if err == nil {
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-time.After(4 * time.Second):
				err = fmt.Errorf("older response did not complete")
			case reason := <-g.oldDone:
				if reason != "" && reason != "canceled" {
					err = fmt.Errorf("older response failed: %s", reason)
				}
			}
		}
	}
	n.mu.Lock()
	n.gate = nil
	n.mu.Unlock()
	return err
}
