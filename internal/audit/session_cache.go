package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

type cachedCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires,omitempty"`
	HTTPOnly bool    `json:"httpOnly,omitempty"`
	Secure   bool    `json:"secure,omitempty"`
	SameSite string  `json:"sameSite,omitempty"`
}

func loginCacheIdentity(persona, email, login string, headers map[string]string, cookies []CookieSpec) string {
	raw, _ := json.Marshal([]any{persona, email, login, headers, cookies})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func personaIdentity(personas []PersonaConfig) []string {
	var ids []string
	for _, p := range personas {
		ids = append(ids, loginCacheIdentity(p.Name, p.Email, p.LoginURL, p.Headers, p.Cookies))
	}
	return ids
}

func sessionCachePath(baseURL, persona string) string {
	u, _ := url.Parse(baseURL)
	host := "local"
	if u != nil && u.Host != "" {
		host = u.String()
	}
	if persona == "" {
		persona = "default"
	}
	sum := sha256.Sum256([]byte(host + "\x00" + persona))
	return filepath.Join(".loupe", "sessions", hex.EncodeToString(sum[:8])+".json")
}

// loadCachedSession injects cached session cookies into the given BrowserContext
// and returns true if valid non-expired cookies were applied.
func loadCachedSession(ctx context.Context, browser *cdp.Browser, browserContextID, baseURL, persona string) bool {
	p := sessionCachePath(baseURL, persona)
	raw, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var cookies []cachedCookie
	if json.Unmarshal(raw, &cookies) != nil || len(cookies) == 0 {
		return false
	}

	now := float64(time.Now().Unix())
	var valid []map[string]any
	for _, c := range cookies {
		if c.Expires > 0 && c.Expires < now {
			continue
		}
		m := map[string]any{
			"name":     c.Name,
			"value":    c.Value,
			"domain":   c.Domain,
			"path":     c.Path,
			"httpOnly": c.HTTPOnly,
			"secure":   c.Secure,
		}
		if c.Expires > 0 {
			m["expires"] = c.Expires
		}
		if c.SameSite != "" {
			m["sameSite"] = c.SameSite
		}
		valid = append(valid, m)
	}
	if len(valid) == 0 {
		return false
	}

	tab, err := browser.NewTabInContext(browserContextID)
	if err != nil {
		return false
	}
	defer browser.CloseTab(tab.ID)
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return false
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Network.enable", nil)
	if _, err := cl.Call(ctx, "Network.setCookies", map[string]any{"cookies": valid}); err != nil {
		return false
	}
	return true
}

// saveCachedSession extracts cookies from the tab via CDP and saves them with 0600 permissions.
func saveCachedSession(ctx context.Context, cl *cdp.Client, baseURL, persona string) {
	raw, err := cl.Call(ctx, "Network.getCookies", map[string]any{"urls": []string{baseURL}})
	if err != nil {
		return
	}
	var wrap struct {
		Cookies []cachedCookie `json:"cookies"`
	}
	if json.Unmarshal(raw, &wrap) != nil || len(wrap.Cookies) == 0 {
		return
	}
	p := sessionCachePath(baseURL, persona)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	b, err := json.Marshal(wrap.Cookies)
	if err != nil {
		return
	}
	_ = os.WriteFile(p, b, 0o600)
}

// sessionStillValid checks whether navigating to baseURL with cached cookies avoids a login redirect.
func sessionStillValid(ctx context.Context, browser *cdp.Browser, browserContextID, baseURL, loginURL string) bool {
	tab, err := browser.NewTabInContext(browserContextID)
	if err != nil {
		return false
	}
	defer browser.CloseTab(tab.ID)
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return false
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Page.enable", nil)
	if _, err := cl.Call(ctx, "Page.navigate", map[string]any{"url": baseURL}); err != nil {
		return false
	}
	waitForLoad(ctx, cl, 5*time.Second)
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    `window.location.href`,
		"returnByValue": true,
	})
	if err != nil {
		return false
	}
	var wrap struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &wrap)
	cur := strings.ToLower(wrap.Result.Value)
	if cur == "" || strings.Contains(cur, "/login") {
		return false
	}
	if loginURL != "" && strings.HasPrefix(cur, strings.ToLower(strings.TrimRight(loginURL, "/"))) {
		return false
	}
	return true
}

// Seed only the current run's login cookies when a manifest subdivides a login into roles.
func copyLoginCookies(ctx context.Context, b *cdp.Browser, from, to, baseURL string) error {
	src, err := b.NewTabInContext(from)
	if err != nil {
		return err
	}
	defer b.CloseTab(src.ID)
	client, err := cdp.DialPage(src.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	defer client.Close()
	raw, err := client.Call(ctx, "Network.getCookies", map[string]any{"urls": []string{baseURL}})
	if err != nil {
		return err
	}
	var jar struct {
		Cookies []cachedCookie `json:"cookies"`
	}
	if err = json.Unmarshal(raw, &jar); err != nil {
		return err
	}
	for i := range jar.Cookies {
		if jar.Cookies[i].Expires < 0 {
			jar.Cookies[i].Expires = 0
		}
	}
	if len(jar.Cookies) == 0 {
		return nil
	}
	dst, err := b.NewTabInContext(to)
	if err != nil {
		return err
	}
	defer b.CloseTab(dst.ID)
	dest, err := cdp.DialPage(dst.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	defer dest.Close()
	_, err = dest.Call(ctx, "Network.setCookies", map[string]any{"cookies": jar.Cookies})
	return err
}
