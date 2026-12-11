package mcp

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
)

// target is the app a tool works on: audit options from loupe.yaml (or a bare url) plus the config itself.
type target struct {
	opts audit.Options
	cfg  *config.File
	path string // config file path ("" when none was found)
}

// loadTarget resolves the tool's `config` argument the way the CLI does (auto-detected in the current folder when
// empty). A bare url works without a config file.
func loadTarget(configPath, url string) (*target, error) {
	autoDetect := true
	if _, err := os.Stat(configPath); configPath != "" && url != "" && os.IsNotExist(err) {
		// A config that is about to be created: work from the url alone.
		configPath = ""
		autoDetect = false
	}
	var cfg *config.File
	var path string
	if autoDetect {
		var err error
		if cfg, path, err = config.Load(configPath); err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
	}
	opts := audit.Options{AutoInputs: true, Dark: true, Mobile: true, ReuseBrowser: true, SessionCache: true, TLSWarnDays: 14, Concurrency: 8, TimeoutSec: 60, OutDir: filepath.Join(".loupe", "latest")}
	flags := map[string]bool{}
	if url != "" {
		flags["url"] = true
		opts.BaseURL = url
	}
	cfg.ApplyToOptions(&opts, flags)
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			opts.ConfigPath = abs
		}
	}
	if opts.BaseURL == "" {
		if cfg == nil {
			return nil, fmt.Errorf("no loupe.yaml found in the current folder: pass config (path of loupe.yaml) or url")
		}
		return nil, fmt.Errorf("%s has no url: set url in it or pass url", path)
	}
	return &target{opts: opts, cfg: cfg, path: path}, nil
}
