package audit

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

type responseLoss struct {
	method, path, origin string
	done                 chan error
	matched              bool
}

func (n *networkInterceptor) lossStep(ctx context.Context, cl *cdp.Client, st manifest.Step) error {
	if st.Action == "assert_response_lost" {
		n.mu.Lock()
		loss := n.loss
		n.mu.Unlock()
		if loss == nil {
			return fmt.Errorf("missing lose_response")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(4 * time.Second):
			return fmt.Errorf("no successful server response matched lose_response")
		case err := <-loss.done:
			n.mu.Lock()
			n.loss = nil
			n.mu.Unlock()
			return err
		}
	}
	if st.Request == nil || st.Request.Method == "" || !strings.HasPrefix(st.Request.Path, "/") {
		return fmt.Errorf("lose_response requires an exact method and path (including query)")
	}
	loss := &responseLoss{path: st.Request.Path, method: st.Request.Method, done: make(chan error, 1)}
	if err := readJS(ctx, cl, "location.origin", &loss.origin); err != nil {
		return err
	}
	n.mu.Lock()
	if n.gate != nil || n.loss != nil {
		n.mu.Unlock()
		return fmt.Errorf("another response interception is active")
	}
	n.loss = loss
	n.enabled = true
	n.mu.Unlock()
	_, err := cl.Call(ctx, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": "*", "requestStage": "Request"}, {"urlPattern": "*", "requestStage": "Response"}}})
	return err
}
func (l *responseLoss) matches(status int, method, raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && status >= 200 && status < 300 && !l.matched && strings.EqualFold(method, l.method) && l.origin == u.Scheme+"://"+u.Host && l.path == u.RequestURI()
}
