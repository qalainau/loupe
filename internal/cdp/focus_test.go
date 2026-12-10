package cdp

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Headless Chrome stops rendering tabs that are not in front. Before DialPage
// turned on focus emulation, a run with N parallel tabs stalled N-1 of them until
// the last one finished, so --concurrency did not make a run shorter. Each tab
// here waits for animation frames, which a stalled tab never gets.
func TestParallelTabsKeepRendering(t *testing.T) {
	if testing.Short() {
		t.Skip("launches Chrome")
	}
	if _, err := FindChrome(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, "")
	if err != nil {
		t.Skip(err)
	}
	defer b.Close()

	const tabs = 4
	frames := func(cl *Client) error {
		callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		_, err := cl.Call(callCtx, "Runtime.evaluate", map[string]any{
			"expression":   `new Promise(done => { let n = 0; const tick = () => (++n >= 30 ? done(n) : requestAnimationFrame(tick)); requestAnimationFrame(tick); })`,
			"awaitPromise": true,
		})
		return err
	}
	clients := make([]*Client, tabs)
	for i := range clients {
		tab, err := b.NewTab()
		if err != nil {
			t.Fatal(err)
		}
		cl, err := DialPage(tab.WebSocketDebuggerURL)
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		clients[i] = cl
	}

	// One tab alone, then all of them at once: parallel tabs must not take longer
	// than about two runs of a single tab.
	start := time.Now()
	if err := frames(clients[0]); err != nil {
		t.Fatalf("a background tab stopped rendering: %v", err)
	}
	single := time.Since(start)

	start = time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, tabs)
	for _, cl := range clients {
		wg.Add(1)
		go func(cl *Client) {
			defer wg.Done()
			errs <- frames(cl)
		}(cl)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a background tab stopped rendering: %v", err)
		}
	}
	parallel := time.Since(start)
	limit := 2*single + 500*time.Millisecond
	if parallel > limit {
		t.Fatalf("%d parallel tabs took %v, one tab took %v (limit %v): background tabs are throttled", tabs, parallel, single, limit)
	}
	t.Logf("one tab %v, %d tabs in parallel %v", single, tabs, parallel)
}

// A tab that another tab was brought in front of (what every screenshot does) must keep its timers and animation
// frames: Chrome throttles occluded windows, which made each variant switch wait about half a second.
func TestTabsBehindAnotherKeepRendering(t *testing.T) {
	if testing.Short() {
		t.Skip("launches Chrome")
	}
	if _, err := FindChrome(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, "")
	if err != nil {
		t.Skip(err)
	}
	defer b.Close()

	var clients []*Client
	for i := 0; i < 4; i++ {
		tab, err := b.NewTab()
		if err != nil {
			t.Fatal(err)
		}
		cl, err := DialPage(tab.WebSocketDebuggerURL)
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		clients = append(clients, cl)
	}
	for _, cl := range clients {
		_, _ = cl.Call(ctx, "Page.bringToFront", nil)
	}
	time.Sleep(300 * time.Millisecond)
	// clients[0] is now behind the other three.
	start := time.Now()
	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := clients[0].Call(callCtx, "Runtime.evaluate", map[string]any{
		"expression":   `new Promise(done => { let n = 0; const tick = () => (++n >= 10 ? done(n) : setTimeout(tick, 10)); setTimeout(tick, 10); }).then(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))`,
		"awaitPromise": true,
	}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Fatalf("10 timers and 2 animation frames in a tab behind another took %v: occluded tabs are throttled", d)
	}
}

func TestStartupTimeout(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 10 * time.Second, "30s": 30 * time.Second, "45": 45 * time.Second, "nope": 10 * time.Second, "-5s": 10 * time.Second} {
		t.Setenv("LOUPE_CHROME_STARTUP_TIMEOUT", in)
		if got := StartupTimeout(); got != want {
			t.Errorf("LOUPE_CHROME_STARTUP_TIMEOUT=%q: got %v, want %v", in, got, want)
		}
	}
}
