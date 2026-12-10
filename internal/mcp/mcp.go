package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/watch"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve runs a stdio JSON-RPC 2.0 MCP server exposing loupe_check and loupe_diff.
func Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		// Notifications have no ID and expect no response.
		if req.ID == nil && req.Method == "notifications/initialized" {
			continue
		}
		resp := HandleRequest(ctx, req)
		if req.ID != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

// HandleRequest dispatches a single MCP JSON-RPC request.
func HandleRequest(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "loupe", "version": "0.3.0"},
			},
		}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": []map[string]any{
					{
						"name":        "loupe_check",
						"description": "Capture screenshots in parallel, run DOM layout/runtime audits, and generate a single Contact Sheet PNG for fast AI visual inspection.",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"config":      map[string]any{"type": "string", "description": "Path to loupe.yaml or loupe.json, including routes, personas, and targets"},
								"url":         map[string]any{"type": "string", "description": "Base URL to inspect (e.g. http://localhost:8000/admin)"},
								"out_dir":     map[string]any{"type": "string", "description": "Output directory (default .loupe/latest)"},
								"cmd":         map[string]any{"type": "string", "description": "Optional local command to start the app before capture"},
								"resource":    map[string]any{"type": "string", "description": "Optional resource slug to inspect"},
								"routes":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Explicit routes instead of auto-discovery"},
								"auto_inputs": map[string]any{"type": "boolean", "description": "Run isolated automatic input checks (default true)"},
								"dark":        map[string]any{"type": "boolean", "description": "Include dark mode variant"},
								"mobile":      map[string]any{"type": "boolean", "description": "Include mobile viewport variant"},
								"rtl":         map[string]any{"type": "boolean", "description": "Include RTL variant"},
								"login_url":   map[string]any{"type": "string", "description": "Optional login URL"},
								"email":       map[string]any{"type": "string", "description": "Optional login email"},
								"password":    map[string]any{"type": "string", "description": "Optional login password"},
								"concurrency": map[string]any{"type": "integer", "description": "Parallel tabs (default 4)"},
							},
							"anyOf": []map[string]any{{"required": []string{"url"}}, {"required": []string{"config"}}},
						},
					},
					{
						"name":        "loupe_diff",
						"description": "Compare baseline and current Loupe capture directories and output changed pages plus a red-highlighted diff Contact Sheet PNG.",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"baseline_dir":  map[string]any{"type": "string", "description": "Path to baseline screenshot directory"},
								"current_dir":   map[string]any{"type": "string", "description": "Path to current screenshot directory"},
								"out_dir":       map[string]any{"type": "string", "description": "Output directory for diff images"},
								"threshold_pct": map[string]any{"type": "number", "description": "Pixel diff percent threshold (default 0.05)"},
							},
							"required": []string{"baseline_dir", "current_dir"},
						},
					},
				},
			},
		}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: err.Error()}}
		}
		switch params.Name {
		case "loupe_check":
			rep, err := runCheck(ctx, params.Arguments)
			if err != nil {
				return toolErr(req.ID, err)
			}
			b, _ := json.MarshalIndent(rep, "", "  ")
			return toolOK(req.ID, string(b))
		case "loupe_diff":
			var args struct {
				BaselineDir  string  `json:"baseline_dir"`
				CurrentDir   string  `json:"current_dir"`
				OutDir       string  `json:"out_dir"`
				ThresholdPct float64 `json:"threshold_pct"`
			}
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return toolErr(req.ID, err)
			}
			if args.ThresholdPct <= 0 {
				args.ThresholdPct = 0.05
			}
			rep, err := audit.DiffDirs(args.BaselineDir, args.CurrentDir, args.OutDir, args.ThresholdPct)
			if err != nil {
				return toolErr(req.ID, err)
			}
			b, _ := json.MarshalIndent(rep, "", "  ")
			return toolOK(req.ID, string(b))
		default:
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("unknown tool %q", params.Name)},
			}
		}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func runCheck(ctx context.Context, args json.RawMessage) (any, error) {
	var input struct {
		Config string `json:"config"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return nil, err
	}
	opts := audit.Options{AutoInputs: true}
	var cfg *config.File
	var flags = make(map[string]bool)
	if input.Config != "" {
		var err error
		cfg, _, err = config.Load(input.Config)
		if err != nil {
			return nil, err
		}
		// Match CLI check defaults for file-driven runs.
		opts = audit.Options{AutoInputs: true, Dark: true, Mobile: true, ReuseBrowser: true, SessionCache: true, TLSWarnDays: 14}
		cfg.ApplyToOptions(&opts, nil)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(args, &fields); err != nil {
			return nil, err
		}
		for key := range fields {
			flags[key] = true
		}
		if flags["routes"] {
			opts.RouteSpecs = nil
		}
	}
	if err := json.Unmarshal(args, &opts); err != nil {
		return nil, err
	}
	if cfg != nil && len(cfg.Targets) > 0 && !flags["url"] {
		if flags["routes"] {
			return nil, fmt.Errorf("configure routes per target or specify url")
		}
		var targets []watch.Target
		for _, t := range cfg.BuildTargets(opts, flags) {
			targets = append(targets, watch.Target{Name: t.Name, Options: t.Options})
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("no configured target has a URL")
		}
		return watch.RunSweep(ctx, targets, cfg.Watch.Concurrency, nil), nil
	}
	return audit.Run(ctx, opts)
}

func toolOK(id any, text string) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		},
	}
}

func toolErr(id any, err error) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"isError": true,
			"content": []map[string]any{{"type": "text", "text": err.Error()}},
		},
	}
}
