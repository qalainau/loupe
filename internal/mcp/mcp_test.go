package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPInitializeAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses, got %d: %s", len(lines), out.String())
	}

	var initResp struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatal(err)
	}
	ins := strings.TrimSpace(initResp.Result.Instructions)
	if n := strings.Count(ins, "\n") + 1; n > 8 {
		t.Fatalf("the instructions should stay short, got %d lines", n)
	}
	for _, want := range []string{"loupe_overview", "loupe_inspect", "loupe_try", "loupe_save", "loupe_check", "need no YAML"} {
		if !strings.Contains(ins, want) {
			t.Fatalf("instructions miss %q:\n%s", want, ins)
		}
	}

	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	var names []string
	for _, tool := range listResp.Result.Tools {
		names = append(names, tool.Name)
	}
	want := "loupe_check loupe_overview loupe_inspect loupe_steps loupe_try loupe_save loupe_diff"
	if strings.Join(names, " ") != want {
		t.Fatalf("tools = %v, want %s", names, want)
	}
}

func call(t *testing.T, name, args string) (text string, isError bool) {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(req+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil || len(resp.Result.Content) == 0 {
		t.Fatalf("bad reply %q: %v", out.String(), err)
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func TestCheckConfigOnlyReportsMissingFile(t *testing.T) {
	text, isErr := call(t, "loupe_check", `{"config":"missing-test-config.yaml"}`)
	if !isErr || !strings.Contains(text, "missing-test-config.yaml") {
		t.Fatal(text)
	}
}

func TestUnknownToolIsAnRPCError(t *testing.T) {
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope","arguments":{}}}`
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(req+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `unknown tool`) {
		t.Fatal(out.String())
	}
}

func TestCheckRoutesAcceptStringOrArray(t *testing.T) {
	for _, raw := range []string{`"/a, /b"`, `["/a","/b"]`} {
		got, err := CheckArgs{Routes: json.RawMessage(raw)}.routeList()
		if err != nil || strings.Join(got, ",") != "/a,/b" {
			t.Fatalf("%s: %v %v", raw, got, err)
		}
	}
	if _, text := (CheckText(context.Background(), CheckArgs{Detail: "all"})); text == nil {
		t.Fatal("an unknown detail value should be refused")
	}
}
