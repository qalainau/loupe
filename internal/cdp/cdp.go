package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"
)

// Browser manages a headless Chrome/Chromium instance speaking CDP.
type Browser struct {
	frontMu sync.Mutex
	cmd     *exec.Cmd
	port    int
	userDir string
	reused  bool
}

type daemonState struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	UserDir string `json:"user_dir"`
	Flags   int    `json:"flags"`
}

// daemonFlags is bumped whenever the warm daemon's launch flags change, so a
// daemon started by an older Loupe is replaced instead of reused.
// 2: background timer/renderer throttling disabled.
// 3: --enable-unsafe-swiftshader (software WebGL).
const daemonFlags = 3

func daemonStatePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "loupe-chrome.json")
	}
	return filepath.Join(home, ".cache", "loupe", "chrome.json")
}

// ChromeLang is the UI language of the Chrome that Loupe starts, so the text of the browser's own validation messages
// does not depend on the language of the machine that runs it.
const ChromeLang = "en-US"

// langArgs are the last arguments of a Chrome launch: the UI language and the one page to open. The browser's own texts
// (validation messages, date pickers) follow the UI language, so it is set here and not left to the operating system; a
// shot with a looks locale still sets its own locale on its tab. macOS Chrome ignores --lang and reads the system
// language, so there it gets -AppleLanguages (whose value is a second word that Chrome then opens as its page).
func langArgs() []string {
	args := []string{"--lang=" + ChromeLang, "--accept-lang=" + ChromeLang}
	if runtime.GOOS == "darwin" {
		return append(args, "-AppleLanguages", "("+ChromeLang+")")
	}
	return append(args, "about:blank")
}

// ConnectOrLaunch reuses a running local Loupe Chrome instance when reuse=true,
// or launches a new persistent/ephemeral headless Chrome instance.
func ConnectOrLaunch(ctx context.Context, bin string, reuse bool) (*Browser, error) {
	if !reuse {
		return Launch(ctx, bin)
	}
	if b := tryConnectDaemon(); b != nil {
		return b, nil
	}
	if bin == "" {
		var err error
		bin, err = FindChrome()
		if err != nil {
			return nil, err
		}
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	userDir, err := os.MkdirTemp("", "loupe-chrome-daemon-*")
	if err != nil {
		return nil, err
	}
	// Detached command (no CommandContext) so Chrome stays warm across CLI invocations.
	cmd := exec.Command(bin,
		"--headless=new",
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-allow-origins=*",
		"--user-data-dir="+userDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-gpu",
		// With the GPU off, WebGL needs the software renderer; without it getContext('webgl2') is null and map libraries crash.
		"--enable-unsafe-swiftshader",
		"--disable-background-networking",
		"--disable-sync",
		"--metrics-recording-only",
		"--hide-scrollbars",
		// Parallel tabs are all "background" windows; without these Chrome throttles their timers and animation frames.
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
	)
	cmd.Args = append(cmd.Args, langArgs()...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(userDir)
		return nil, err
	}
	if err := waitCDPReady(ctx, port); err != nil {
		_ = cmd.Process.Kill()
		_ = os.RemoveAll(userDir)
		return nil, err
	}
	stPath := daemonStatePath()
	_ = os.MkdirAll(filepath.Dir(stPath), 0o755)
	raw, _ := json.Marshal(daemonState{Port: port, PID: cmd.Process.Pid, UserDir: userDir, Flags: daemonFlags})
	_ = os.WriteFile(stPath, raw, 0o644)
	return &Browser{cmd: cmd, port: port, userDir: userDir, reused: true}, nil
}

// StopDaemon kills any warm Chrome daemon previously started by ConnectOrLaunch.
func StopDaemon() error {
	stPath := daemonStatePath()
	raw, err := os.ReadFile(stPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var st daemonState
	if json.Unmarshal(raw, &st) == nil {
		if st.PID > 0 {
			if proc, err := os.FindProcess(st.PID); err == nil {
				_ = proc.Kill()
			}
		}
		if st.UserDir != "" {
			_ = os.RemoveAll(st.UserDir)
		}
	}
	return os.Remove(stPath)
}

func tryConnectDaemon() *Browser {
	raw, err := os.ReadFile(daemonStatePath())
	if err != nil {
		return nil
	}
	var st daemonState
	if json.Unmarshal(raw, &st) != nil || st.Port <= 0 {
		return nil
	}
	if st.Flags != daemonFlags {
		_ = StopDaemon()
		return nil
	}
	client := &http.Client{Timeout: 300 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", st.Port))
	if err != nil {
		return nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	return &Browser{port: st.Port, userDir: st.UserDir, reused: true}
}

// StartupTimeout is how long Loupe waits for Chrome's DevTools endpoint after
// starting it: 10 seconds, or LOUPE_CHROME_STARTUP_TIMEOUT (a Go duration such
// as "30s", or whole seconds) on slow machines such as CI runners.
func StartupTimeout() time.Duration {
	v := strings.TrimSpace(os.Getenv("LOUPE_CHROME_STARTUP_TIMEOUT"))
	if v == "" {
		return 10 * time.Second
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 10 * time.Second
}

func waitCDPReady(ctx context.Context, port int) error {
	deadline := time.Now().Add(StartupTimeout())
	versionURL := fmt.Sprintf("http://127.0.0.1:%d/json/version", port)
	for time.Now().Before(deadline) {
		resp, err := http.Get(versionURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
	return errors.New("timed out waiting for Chrome DevTools Protocol")
}

// LockFront serializes Page.bringToFront: a capture that brings its tab to the front keeps it there until it is done.
func (b *Browser) LockFront() func() {
	b.frontMu.Lock()
	return b.frontMu.Unlock
}

// Target represents a single browser tab exposed by CDP.
type Target struct {
	ID                   string `json:"id"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// Message is a raw CDP JSON-RPC frame (response or event).
type Message struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// FindChrome locates a local Chrome/Chromium executable.
func FindChrome() (string, error) {
	if envBin := os.Getenv("LOUPE_CHROME"); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin, nil
		}
		return "", fmt.Errorf("LOUPE_CHROME %q not found", envBin)
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if root := os.Getenv(env); root != "" {
				candidates = append(candidates,
					filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
					filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
				)
			}
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("Chrome/Chromium binary not found (set LOUPE_CHROME to override)")
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Launch starts a headless Chrome instance and waits until its CDP endpoint responds.
func Launch(ctx context.Context, bin string) (*Browser, error) {
	if bin == "" {
		var err error
		bin, err = FindChrome()
		if err != nil {
			return nil, err
		}
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	userDir, err := os.MkdirTemp("", "loupe-chrome-*")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--headless=new",
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-allow-origins=*",
		"--user-data-dir="+userDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-gpu",
		// With the GPU off, WebGL needs the software renderer; without it getContext('webgl2') is null and map libraries crash.
		"--enable-unsafe-swiftshader",
		"--disable-background-networking",
		"--disable-sync",
		"--metrics-recording-only",
		"--hide-scrollbars",
		// Parallel tabs are all "background" windows; without these Chrome throttles their timers and animation frames.
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
	)
	cmd.Args = append(cmd.Args, langArgs()...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(userDir)
		return nil, err
	}

	deadline := time.Now().Add(StartupTimeout())
	versionURL := fmt.Sprintf("http://127.0.0.1:%d/json/version", port)
	for time.Now().Before(deadline) {
		resp, err := http.Get(versionURL)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return &Browser{cmd: cmd, port: port, userDir: userDir}, nil
			}
		}
		select {
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			_ = os.RemoveAll(userDir)
			return nil, ctx.Err()
		case <-time.After(75 * time.Millisecond):
		}
	}
	_ = cmd.Process.Kill()
	_ = os.RemoveAll(userDir)
	return nil, errors.New("timed out waiting for Chrome DevTools Protocol")
}

// Close shuts down Chrome unless this Browser is a shared warm daemon.
func (b *Browser) Close() {
	if b == nil || b.reused {
		return
	}
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_, _ = b.cmd.Process.Wait()
	}
	if b.userDir != "" {
		_ = os.RemoveAll(b.userDir)
	}
}

// NewTab opens a blank browser tab in the default context and returns its CDP target metadata.
func (b *Browser) NewTab() (Target, error) {
	return b.NewTabInContext("")
}

// CreateContext creates an isolated incognito BrowserContext inside the shared Chrome process.
func (b *Browser) CreateContext(ctx context.Context) (string, error) {
	return b.createContext(ctx, map[string]any{"disposeOnDetach": false})
}

// CreateReplayContext isolates storage and prevents direct HTTP(S) connections,
// including loopback requests and connections from child targets.
func (b *Browser) CreateReplayContext(ctx context.Context) (string, error) {
	return b.createContext(ctx, map[string]any{"proxyServer": "http://127.0.0.1:0", "proxyBypassList": "<-loopback>"})
}

func (b *Browser) createContext(ctx context.Context, params map[string]any) (string, error) {
	cl, err := b.dialBrowser()
	if err != nil {
		return "", err
	}
	defer cl.Close()
	raw, err := cl.Call(ctx, "Target.createBrowserContext", params)
	if err != nil {
		return "", err
	}
	var res struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	return res.BrowserContextID, nil
}

// DisposeContext destroys a previously created BrowserContext and all its tabs/cookies.
func (b *Browser) DisposeContext(ctx context.Context, browserContextID string) {
	if browserContextID == "" {
		return
	}
	cl, err := b.dialBrowser()
	if err != nil {
		return
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Target.disposeBrowserContext", map[string]any{"browserContextId": browserContextID})
}

// NewTabInContext opens a blank tab inside the given BrowserContext (or default if empty).
func (b *Browser) NewTabInContext(browserContextID string) (Target, error) {
	if browserContextID == "" {
		req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/json/new?about:blank", b.port), nil)
		if err != nil {
			return Target{}, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return Target{}, err
		}
		defer resp.Body.Close()
		var t Target
		if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
			return Target{}, err
		}
		return t, nil
	}

	cl, err := b.dialBrowser()
	if err != nil {
		return Target{}, err
	}
	defer cl.Close()
	raw, err := cl.Call(context.Background(), "Target.createTarget", map[string]any{
		"url":              "about:blank",
		"browserContextId": browserContextID,
	})
	if err != nil {
		return Target{}, err
	}
	var res struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return Target{}, err
	}
	return Target{
		ID:                   res.TargetID,
		WebSocketDebuggerURL: fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", b.port, res.TargetID),
	}, nil
}

func (b *Browser) dialBrowser() (*Client, error) {
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", b.port))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var ver struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ver); err != nil {
		return nil, err
	}
	if ver.WebSocketDebuggerURL == "" {
		return nil, errors.New("browser webSocketDebuggerUrl missing")
	}
	return Dial(ver.WebSocketDebuggerURL)
}

// CloseTab closes a tab by target ID.
func (b *Browser) CloseTab(id string) {
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/close/%s", b.port, id), nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// Client is a lightweight CDP WebSocket session for a single tab.
type Client struct {
	ws        *websocket.Conn
	nextID    atomic.Int64
	mu        sync.Mutex
	pending   map[int64]chan Message
	Events    chan Message
	done      chan struct{}
	closeOnce sync.Once
}

// Dial connects to a tab's WebSocketDebuggerURL.
// DialPage connects to a page target and keeps it rendering while it is not the
// foreground tab. Headless Chrome throttles background tabs: without focus
// emulation, every tab but the last one opened stalls until the others finish,
// so raising concurrency did not shorten a run.
func DialPage(wsURL string) (*Client, error) {
	cl, err := Dial(wsURL)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = cl.Call(ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true})
	return cl, nil
}

func Dial(wsURL string) (*Client, error) {
	cfg, err := websocket.NewConfig(wsURL, "http://127.0.0.1/")
	if err != nil {
		return nil, err
	}
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		return nil, err
	}
	ws.MaxPayloadBytes = 64 * 1024 * 1024
	cl := &Client{
		ws:      ws,
		pending: make(map[int64]chan Message),
		Events:  make(chan Message, 512),
		done:    make(chan struct{}),
	}
	go cl.readLoop()
	return cl, nil
}

func (c *Client) readLoop() {
	defer c.Close()
	for {
		var raw string
		if err := websocket.Message.Receive(c.ws, &raw); err != nil {
			return
		}
		var m Message
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			continue
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		} else if m.Method != "" {
			select {
			case c.Events <- m:
			default:
			}
		}
	}
}

// Close shuts down the WebSocket connection.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.ws.Close()
	})
}

// Call sends a CDP command and waits for its response.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan Message, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, _ := json.Marshal(req)
	if err := websocket.Message.Send(c.ws, string(b)); err != nil {
		return nil, err
	}

	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("CDP %s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("CDP connection closed")
	}
}
