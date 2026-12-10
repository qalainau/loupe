package audit

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

var errAmbientRequests = errors.New("request assertion unverified: matching background traffic was already active before the action")

type actionCheckpoint struct {
	baseline map[string]int
	document *float64
	fields   *[32]byte
}

func (c *actionCheckpoint) verify(ctx context.Context, cl *cdp.Client, network *networkInterceptor, st manifest.Step) error {
	switch st.Action {
	case "mark_retry", "mark_requests", "assert_request", "assert_no_request", "assert_request_count":
		if network == nil {
			return fmt.Errorf("network observer unavailable")
		}
		if st.Action == "mark_requests" || st.Action == "mark_retry" {
			var origin string
			if st.Action == "mark_retry" {
				if st.Request == nil || st.Request.Method == "" || st.Request.Path == "" {
					return fmt.Errorf("mark_retry requires an exact method and path")
				}
				if err := readJS(ctx, cl, "location.origin", &origin); err != nil {
					return err
				}
			}
			network.startObservation(st.Request)
			if origin != "" {
				network.mu.Lock()
				network.exactOrigin = origin
				network.mu.Unlock()
			}
			if err := observeFor(ctx, 350*time.Millisecond); err != nil {
				return err
			}
			c.baseline = network.takeObservation(false)
			return nil
		}
		if c.baseline == nil {
			return fmt.Errorf("missing mark_requests")
		}
		wait := time.Duration(st.DurationMs) * time.Millisecond
		if wait <= 0 {
			wait = 500 * time.Millisecond
		}
		if err := observeFor(ctx, wait); err != nil {
			return err
		}
		events := network.takeObservation(true)
		total, newRequests := 0, 0
		for key, count := range events {
			total += count
			if c.baseline[key] == 0 {
				newRequests += count
			}
		}
		c.baseline = nil
		if st.Action == "assert_request_count" {
			if total != newRequests {
				return errAmbientRequests
			}
			want, e := strconv.Atoi(st.Value)
			if e != nil || want < 0 || total != want {
				return fmt.Errorf("expected %s matching requests, observed %d", st.Value, total)
			}
			return nil
		}
		if total > 0 && newRequests == 0 {
			return errAmbientRequests
		}
		if (newRequests > 0) != (st.Action == "assert_request") {
			return fmt.Errorf("observed %d new matching requests after checkpoint", newRequests)
		}

	case "mark_document", "assert_reloaded", "assert_same_document":
		var origin float64
		if err := readJS(ctx, cl, "performance.timeOrigin", &origin); err != nil {
			return err
		}
		if st.Action == "mark_document" {
			c.document = &origin
			return nil
		}
		if c.document == nil {
			return fmt.Errorf("missing mark_document")
		}
		if (*c.document != origin) != (st.Action == "assert_reloaded") {
			return fmt.Errorf("unexpected document reload state")
		}
	case "remember_form_values", "assert_form_values", "assert_form_changed":
		var values string
		err := readJS(ctx, cl, fmt.Sprintf(`(()=>{
            const selector=%s, scope=selector?document.querySelector(selector):document;
            if(!scope) throw new Error('form scope missing');
            const fields=Array.from(scope.querySelectorAll('input,textarea,select')).filter(e=>
                !['password','file','hidden','button','submit','image','reset'].includes(e.type) &&
                (selector || !e.closest('dialog,[role=dialog]')));
            if(!fields.length) throw new Error('no comparable controls');
            return JSON.stringify(fields.map(e=>[e.name,e.id,e.type,
                e.matches('[type=checkbox],[type=radio]')?e.checked:
                e.multiple?Array.from(e.selectedOptions,o=>o.value):e.value]));
        })()`, jsStr(st.Selector)), &values)
		if err != nil {
			return fmt.Errorf("cannot compare form values: %w", err)
		}
		hash := sha256.Sum256([]byte(values))
		if st.Action == "remember_form_values" {
			c.fields = &hash
			return nil
		}
		if c.fields == nil {
			return fmt.Errorf("missing remember_form_values")
		}
		if (*c.fields == hash) != (st.Action == "assert_form_values") {
			return fmt.Errorf("form values did not match declared outcome")
		}
	}
	return nil
}

func observeFor(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
