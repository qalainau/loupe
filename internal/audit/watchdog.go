package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

// Bounds on how long a tab may stay silent. A renderer that hangs (seen on reused tabs) never answers, and without a bound
// the call waits for the whole run's timeout. Variables so tests can lower them.
var (
	callTimeout      = 30 * time.Second // one CDP call of a capture
	groupBaseTimeout = 20 * time.Second // a group: base + per item (+ the items' wait_ms), at least groupMinTimeout
	groupItemTimeout = 15 * time.Second
	groupMinTimeout  = 60 * time.Second
)

// stallError says a tab stopped responding.
type stallError struct{ what string }

func (e *stallError) Error() string { return "page stopped responding (" + e.what + ")" }

// callT is cl.Call that gives up after d. It returns a *stallError when only that deadline (not ctx) ended the wait.
func callT(ctx context.Context, cl *cdp.Client, method string, params any, d time.Duration) (json.RawMessage, error) {
	cctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	r, err := cl.Call(cctx, method, params)
	if err != nil && ctx.Err() == nil && errors.Is(cctx.Err(), context.DeadlineExceeded) {
		return nil, &stallError{what: fmt.Sprintf("CDP %s did not answer within %s", method, d.Round(time.Millisecond))}
	}
	return r, err
}

// groupTimeout is the deadline of one group capture: it cancels every call of the group, including those inside helpers.
func groupTimeout(grp shotGroup) time.Duration {
	d := groupBaseTimeout
	for _, it := range grp.items {
		d += groupItemTimeout + time.Duration(it.spec.WaitMs)*time.Millisecond
	}
	if d < groupMinTimeout {
		d = groupMinTimeout
	}
	return d
}
