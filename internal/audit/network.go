package audit

import (
	"context"
	"encoding/json"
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

// networkInterceptor manages CDP Fetch.requestPaused rules (slow / block) for a single tab.
type networkInterceptor struct {
	mu      sync.Mutex
	enabled bool
	rules   []netRule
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
	wasEnabled := n.enabled
	n.rules = nil
	n.enabled = false
	n.mu.Unlock()

	if wasEnabled {
		_, err := cl.Call(ctx, "Fetch.disable", nil)
		return err
	}
	return nil
}

func (n *networkInterceptor) handlePaused(ctx context.Context, cl *cdp.Client, params json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL string `json:"url"`
		} `json:"request"`
	}
	if json.Unmarshal(params, &p) != nil || p.RequestID == "" {
		return
	}

	n.mu.Lock()
	rules := append([]netRule(nil), n.rules...)
	n.mu.Unlock()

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
