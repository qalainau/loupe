package audit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

type replayResource struct {
	ID, Kind, MIME string
	Status         int
	Headers        map[string]string
}

func cloneResources(resources map[string]replayResource) map[string]replayResource {
	copy := make(map[string]replayResource, len(resources))
	for url, r := range resources {
		copy[url] = r
	}
	return copy
}

// replayNotes collects things the replay deliberately did not reproduce, so a caller can report them without failing the check.
type replayNotes struct {
	mu      sync.Mutex
	blocked map[string]int
	typed   int // uncaught fetch failures after a typed character: the page asked the network, which the replay cuts on purpose
}

type replayNotesKey struct{}

func (n *replayNotes) add(s string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.blocked == nil {
		n.blocked = map[string]int{}
	}
	n.blocked[s]++
}

func (n *replayNotes) addTyped() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.typed++
}

// typedDetail reports requests the page made in response to typing. The replay is offline by design, so their
// failure says nothing about the app: it is a note, and the input checks keep their results.
func (n *replayNotes) typedDetail() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.typed == 0 {
		return ""
	}
	return fmt.Sprintf("typing made the page request the network %d time(s); the offline replay blocks these, so what they return is not checked", n.typed)
}

func (n *replayNotes) detail() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.blocked) == 0 {
		return ""
	}
	var parts []string
	for k, c := range n.blocked {
		parts = append(parts, fmt.Sprintf("%s x%d", k, c))
	}
	sort.Strings(parts)
	return "state-changing request(s) made while the page loaded were blocked, not replayed: " + strings.Join(parts, ", ")
}

func replayNotesFrom(ctx context.Context) *replayNotes {
	n, _ := ctx.Value(replayNotesKey{}).(*replayNotes)
	return n
}

var errInputException = errors.New("application exception while exercising input")

// Replay previously captured GET responses, including data used to initialize the controls.
// No cookies or storage are copied. A dead proxy also covers new tabs and workers.
func withInputReplay(ctx context.Context, browser *cdp.Browser, source *cdp.Client, spec ShotSpec, resources map[string]replayResource, run func(*cdp.Client, func()) error) error {
	var tree struct {
		FrameTree struct {
			Frame struct{ URL, URLFragment string }
		}
	}
	raw, err := source.Call(ctx, "Page.getResourceTree", nil)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &tree); err != nil {
		return err
	}
	frame := tree.FrameTree.Frame
	if _, ok := resources[frame.URL]; !ok {
		return fmt.Errorf("original document response unavailable")
	}
	id, err := browser.CreateReplayContext(ctx)
	if err != nil {
		return err
	}
	defer browser.DisposeContext(context.Background(), id)
	tab, err := browser.NewTabInContext(id)
	if err != nil {
		return err
	}
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	defer cl.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	loaded := make(chan struct{}, 1)
	var editing atomic.Bool
	var exception atomic.Bool
	var lastBlock atomic.Int64 // when Loupe last failed a request of the replayed page (UnixNano)
	problems := make(chan string, 1)
	warn := func(s string) {
		select {
		case problems <- s:
		default:
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-cl.Events:
				if !ok {
					return
				}
				switch ev.Method {
				case "Page.loadEventFired":
					select {
					case loaded <- struct{}{}:
					default:
					}
				case "Runtime.exceptionThrown":
					// A request Loupe blocked makes the page's own code throw or reject: fetch says "Failed to fetch", Livewire
					// rejects with an object whose status, body and json are null. Those follow from the replay, not from the app.
					raw := string(ev.Params)
					recentBlock := time.Since(time.Unix(0, lastBlock.Load())) < 5*time.Second
					blocked := strings.Contains(raw, "Failed to fetch") || strings.Contains(raw, "NetworkError when attempting to fetch") ||
						recentBlock && (strings.Contains(raw, "Network Error") || strings.Contains(raw, `"name":"status","type":"object","value":"null"`))
					notes := replayNotesFrom(ctx)
					switch {
					case blocked && editing.Load():
						// A live search or autosave asked the network after a typed character.
						if notes != nil {
							notes.addTyped()
						}
					case blocked:
						// The page asked the network while loading; the blocked request itself is already recorded.
					case editing.Load():
						exception.Store(true)
					default:
						warn("script exception during offline replay")
					}
				case "Fetch.requestPaused":
					var p struct {
						RequestID, ResourceType string
						Request                 struct{ URL, Method string }
					}
					if json.Unmarshal(ev.Params, &p) != nil {
						continue
					}
					r, ok := resources[p.Request.URL]
					var body struct {
						Body          string
						Base64Encoded bool
					}
					if ok && p.Request.Method == "GET" && (r.Kind == "Document" && p.Request.URL == frame.URL || r.Kind == "Script" || r.Kind == "Stylesheet" || r.Kind == "Image" || r.Kind == "Font" || !editing.Load() && (r.Kind == "Fetch" || r.Kind == "XHR") || strings.Contains(r.MIME, "javascript")) {
						res, err := source.Call(ctx, "Network.getResponseBody", map[string]any{"requestId": r.ID})
						ok = err == nil && json.Unmarshal(res, &body) == nil
					} else {
						ok = false
					}
					if !ok {
						if notes := replayNotesFrom(ctx); notes != nil && !editing.Load() && p.Request.Method != "GET" && (p.ResourceType == "Fetch" || p.ResourceType == "XHR") {
							// State-changing requests are never replayed, by design. The page asked for one while it was loading
							// (wire:init, lazy components, polling); that is not a missing resource, so record it as a note.
							notes.add(p.Request.Method + " " + p.Request.URL)
							lastBlock.Store(time.Now().UnixNano())
							_, _ = cl.Call(ctx, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
							continue
						}
						if !editing.Load() && (p.ResourceType == "Fetch" || p.ResourceType == "XHR" || p.Request.Method != "GET") || p.ResourceType == "Document" || p.ResourceType == "Script" || p.ResourceType == "Stylesheet" {
							warn("required resource unavailable in offline replay")
						}
						lastBlock.Store(time.Now().UnixNano())
						_, _ = cl.Call(ctx, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
						continue
					}
					content := body.Body
					if !body.Base64Encoded {
						content = base64.StdEncoding.EncodeToString([]byte(content))
					}
					headers := []map[string]string{{"name": "Content-Type", "value": r.MIME}}
					for k, v := range r.Headers {
						switch strings.ToLower(k) {
						case "access-control-allow-origin", "access-control-allow-credentials", "content-security-policy", "cross-origin-resource-policy", "cross-origin-embedder-policy":
							headers = append(headers, map[string]string{"name": k, "value": v})
						}
					}
					if p.ResourceType == "Document" {
						headers = append(headers, map[string]string{"name": "Content-Security-Policy", "value": "connect-src http: https:; worker-src 'none'; frame-src 'none'; object-src 'none'; form-action 'none'; sandbox allow-scripts allow-same-origin"})
					}
					_, err := cl.Call(ctx, "Fetch.fulfillRequest", map[string]any{"requestId": p.RequestID, "responseCode": r.Status, "responseHeaders": headers, "body": content})
					if err != nil {
						warn("resource replay failed")
					}
				}
			}
		}
	}()
	for _, cmd := range []string{"Page.enable", "Runtime.enable", "Fetch.enable"} {
		if _, err := cl.Call(ctx, cmd, nil); err != nil {
			return err
		}
	}
	if _, err = cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": spec.Width, "height": spec.Height, "deviceScaleFactor": 1, "mobile": spec.Mobile}); err != nil {
		return err
	}
	if spec.Dark {
		if _, err = cl.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": "dark"}}}); err != nil {
			return err
		}
	}
	if err = navigate(ctx, cl, frame.URL+frame.URLFragment); err != nil {
		return err
	}
	select {
	case <-loaded:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return fmt.Errorf("offline document did not load")
	}
	if spec.WaitMs < 100 {
		spec.WaitMs = 100
	}
	if spec.WaitMs > 0 {
		select {
		case <-time.After(time.Duration(spec.WaitMs) * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case msg := <-problems:
		return fmt.Errorf("%s", msg)
	default:
	}
	err = run(cl, func() { editing.Store(true) })
	if exception.Load() {
		return errInputException
	}
	select {
	case msg := <-problems:
		return fmt.Errorf("%s", msg)
	default:
		return err
	}
}

func readJS(ctx context.Context, cl *cdp.Client, expression string, out any) error {
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "awaitPromise": true})
	if err != nil {
		return err
	}
	var wrap struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err = json.Unmarshal(raw, &wrap); err != nil {
		return err
	}
	if wrap.ExceptionDetails.Text != "" || wrap.ExceptionDetails.Exception.Description != "" {
		reason := wrap.ExceptionDetails.Exception.Description
		if reason == "" {
			reason = wrap.ExceptionDetails.Text
		}
		if i := strings.IndexByte(reason, '\n'); i >= 0 {
			reason = reason[:i]
		}
		return fmt.Errorf("could not inspect replay state: %s", reason)
	}
	if len(wrap.Result.Value) == 0 {
		return fmt.Errorf("could not inspect replay state")
	}
	return json.Unmarshal(wrap.Result.Value, out)
}

func inputInventory(ctx context.Context, cl *cdp.Client) (inputPage, error) {
	var page inputPage
	err := readJS(ctx, cl, strings.TrimSpace(inputFieldsJS)+"()", &page)
	return page, err
}
