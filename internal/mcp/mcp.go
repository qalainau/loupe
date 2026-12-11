package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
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

// Serve runs a stdio JSON-RPC 2.0 MCP server exposing the Loupe tools (see toolList).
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

const instructions = `Writing a project-specific check (a scenario in loupe.yaml), step by step:
1. loupe_overview: the map of the app, one line per page.
2. loupe_inspect {route}: the fields (with selectors and limits) and buttons of one page.
3. loupe_steps: the step actions and the keys each needs (only when unsure).
4. loupe_try {route, steps}: run the steps once without saving; fix what it reports.
5. loupe_save {route, name, steps}: append the scenario to loupe.yaml (run:true saves only a PASS).
6. loupe_check: run everything and read the short summary (detail:"failed" for the findings).
The built-in checks (layout, looks, editing rules) need no YAML. Write YAML only for what is specific to this app: what should happen when this field gets this input.`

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
				"serverInfo":      map[string]any{"name": "loupe", "version": version},
				"instructions":    instructions,
			},
		}
	case "tools/list":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolList()}}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: err.Error()}}
		}
		if len(params.Arguments) == 0 {
			params.Arguments = json.RawMessage("{}")
		}
		text, err, known := callTool(ctx, params.Name, params.Arguments)
		if !known {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("unknown tool %q", params.Name)},
			}
		}
		if err != nil {
			return toolErr(req.ID, err)
		}
		return toolOK(req.ID, text)
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func callTool(ctx context.Context, name string, args json.RawMessage) (text string, err error, known bool) {
	decode := func(v any) error {
		if err := json.Unmarshal(args, v); err != nil {
			return fmt.Errorf("arguments: %w", err)
		}
		return nil
	}
	known = true
	switch name {
	case "loupe_check":
		var a CheckArgs
		if err = decode(&a); err == nil {
			text, err = CheckText(ctx, a)
		}
	case "loupe_overview":
		var a OverviewArgs
		if err = decode(&a); err == nil {
			text, err = OverviewText(ctx, a)
		}
	case "loupe_inspect":
		var a InspectArgs
		if err = decode(&a); err == nil {
			text, err = InspectText(ctx, a)
		}
	case "loupe_steps":
		var a struct {
			Group  string `json:"group"`
			Action string `json:"action"`
		}
		if err = decode(&a); err == nil {
			text, err = StepsText(a.Group, a.Action)
		}
	case "loupe_try":
		var a TryArgs
		if err = decode(&a); err == nil {
			text, err = TryText(ctx, a)
		}
	case "loupe_save":
		var a SaveArgs
		if err = decode(&a); err == nil {
			text, err = SaveText(ctx, a)
		}
	case "loupe_diff":
		var a struct {
			BaselineDir  string  `json:"baseline_dir"`
			CurrentDir   string  `json:"current_dir"`
			OutDir       string  `json:"out_dir"`
			ThresholdPct float64 `json:"threshold_pct"`
		}
		if err = decode(&a); err == nil {
			text, err = diffText(a.BaselineDir, a.CurrentDir, a.OutDir, a.ThresholdPct)
		}
	default:
		known = false
	}
	return text, err, known
}

// diffText summarises a directory comparison: the counts, the changed shots (largest change first) and the sheet.
func diffText(baseline, current, out string, threshold float64) (string, error) {
	if baseline == "" || current == "" {
		return "", fmt.Errorf("baseline_dir and current_dir are required")
	}
	if threshold <= 0 {
		threshold = 0.05
	}
	rep, err := audit.DiffDirs(baseline, current, out, threshold)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff: %d changed, %d unchanged, %d added, %d missing\n", rep.Changed, rep.Unchanged, len(rep.Added), len(rep.Missing))
	changed := make([]int, 0, len(rep.Results))
	for i, r := range rep.Results {
		if r.Changed {
			changed = append(changed, i)
		}
	}
	sort.Slice(changed, func(x, y int) bool { return rep.Results[changed[x]].DiffPercent > rep.Results[changed[y]].DiffPercent })
	for n, i := range changed {
		if n == 30 {
			fmt.Fprintf(&b, "... and %d more changed\n", len(changed)-30)
			break
		}
		r := rep.Results[i]
		fmt.Fprintf(&b, "CHANGED %s  %.2f%%  %s\n", r.Name, r.DiffPercent, r.DiffImagePath)
	}
	for _, n := range rep.Added {
		fmt.Fprintf(&b, "ADDED %s\n", n)
	}
	for _, n := range rep.Missing {
		fmt.Fprintf(&b, "MISSING %s\n", n)
	}
	if rep.DiffSheet != "" {
		b.WriteString("sheet: " + rep.DiffSheet + "\n")
	}
	return b.String(), nil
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
