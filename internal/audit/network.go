package audit

import (
	"context"
	"encoding/json"
	"github.com/qalainau/loupe/internal/manifest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

type netRule struct {
	pattern string
	delayMs int
	block   bool
}

// networkInterceptor manages CDP Fetch.requestPaused rules (slow / block / read-only) for a single tab.
type networkInterceptor struct {
	expectedResponses map[string]bool
	exactOrigin       string
	loss              *responseLoss
	gate              *responseGate
	watching          bool
	requestFilter     *manifest.RequestMatch
	observed          map[string]int
	mu                sync.Mutex
	enabled           bool
	readOnly          bool
	rules             []netRule
}

func (n *networkInterceptor) enableReadOnly(ctx context.Context, cl *cdp.Client) error {
	n.mu.Lock()
	n.readOnly = true
	needEnable := !n.enabled
	n.enabled = true
	n.mu.Unlock()
	if needEnable {
		_, err := cl.Call(ctx, "Fetch.enable", map[string]any{
			"patterns": []map[string]any{{"urlPattern": "*"}},
		})
		return err
	}
	return nil
}

func (n *networkInterceptor) addRule(ctx context.Context, cl *cdp.Client, r netRule) error {
	n.mu.Lock()
	n.rules = append(n.rules, r)
	needEnable := !n.enabled
	n.enabled = true
	n.mu.Unlock()

	if needEnable {
		_, err := cl.Call(ctx, "Fetch.enable", map[string]any{
			"patterns": []map[string]any{{"urlPattern": "*"}},
		})
		return err
	}
	return nil
}

func (n *networkInterceptor) clear(ctx context.Context, cl *cdp.Client) error {
	n.mu.Lock()
	gate := n.gate
	n.gate = nil
	n.loss = nil
	held := ""
	if gate != nil {
		held = gate.id
	}
	wasEnabled := n.enabled && !n.readOnly
	n.rules = nil
	n.enabled = n.readOnly
	n.mu.Unlock()

	if held != "" && !wasEnabled {
		_, _ = cl.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": held})
	}
	if wasEnabled {
		_, err := cl.Call(ctx, "Fetch.disable", nil)
		return err
	}
	return nil
}

func (n *networkInterceptor) handlePaused(ctx context.Context, cl *cdp.Client, params json.RawMessage) {
	var p struct {
		RequestID      string `json:"requestId"`
		NetworkID      string `json:"networkId"`
		ResponseStatus int    `json:"responseStatusCode"`
		Request        struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
		return
	}

	n.mu.Lock()
	if p.ResponseStatus != 0 {
		if l := n.loss; l != nil && l.matches(p.ResponseStatus, p.Request.Method, p.Request.URL) {
			l.matched = true
			n.mu.Unlock()
			go func() {
				_, err := cl.Call(ctx, "Fetch.failRequest", map[string]string{"requestId": p.RequestID, "errorReason": "ConnectionReset"})
				l.done <- err
			}()
			return
		}
		gate := n.gate
		if gate != nil && gate.id == "" && gate.matches(gate.path, p.Request.Method, p.Request.URL) {
			gate.status = p.ResponseStatus
			gate.id = p.RequestID
			gate.oldNetworkID = p.NetworkID
			close(gate.ready)
			n.mu.Unlock()
			return
		}
		if gate != nil && gate.id != "" && gate.latestNetworkID == "" && gate.matches(gate.latestPath, p.Request.Method, p.Request.URL) {
			gate.latestStatus = p.ResponseStatus
			gate.latestNetworkID = p.NetworkID
		}
		n.mu.Unlock()
		go cl.Call(ctx, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID})
		return
	}
	readOnly := n.readOnly
	rules := append([]netRule(nil), n.rules...)
	n.mu.Unlock()

	// Production read-only guard: block all state-mutating HTTP methods.
	if readOnly {
		switch strings.ToUpper(p.Request.Method) {
		case "POST", "PUT", "PATCH", "DELETE":
			go func() {
				_, _ = cl.Call(ctx, "Fetch.failRequest", map[string]any{
					"requestId":   p.RequestID,
					"errorReason": "BlockedByClient",
				})
			}()
			return
		}
	}

	var matched *netRule
	for i := len(rules) - 1; i >= 0; i-- {
		if rules[i].pattern == "" || strings.Contains(p.Request.URL, rules[i].pattern) {
			matched = &rules[i]
			break
		}
	}

	go func() {
		if matched != nil && matched.block {
			_, _ = cl.Call(ctx, "Fetch.failRequest", map[string]any{
				"requestId":   p.RequestID,
				"errorReason": "Failed",
			})
			return
		}
		if matched != nil && matched.delayMs > 0 {
			select {
			case <-time.After(time.Duration(matched.delayMs) * time.Millisecond):
			case <-ctx.Done():
				return
			}
		}
		_, _ = cl.Call(ctx, "Fetch.continueRequest", map[string]any{
			"requestId": p.RequestID,
		})
	}()
}

func (n *networkInterceptor) startObservation(filter *manifest.RequestMatch) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.watching = true
	n.exactOrigin = ""
	n.requestFilter = filter
	n.observed = make(map[string]int)
}

func (n *networkInterceptor) noteRequest(method, rawURL string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.watching {
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	f := n.requestFilter
	path := u.EscapedPath()
	if n.exactOrigin != "" {
		if u.Scheme+"://"+u.Host != n.exactOrigin {
			return
		}
		path = u.RequestURI()
	}
	if f != nil && ((f.Method != "" && !strings.EqualFold(f.Method, method)) || (f.Path != "" && f.Path != path)) {
		return
	}
	n.observed[method+" "+u.Host+u.EscapedPath()]++
}

func (n *networkInterceptor) takeObservation(stop bool) map[string]int {
	n.mu.Lock()
	defer n.mu.Unlock()
	events := n.observed
	n.observed = make(map[string]int)
	n.watching = !stop
	return events
}

func (n *networkInterceptor) expectedResponse(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.expectedResponses[id]
}
func (n *networkInterceptor) recordGateActive() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.gate != nil && n.gate.record
}
