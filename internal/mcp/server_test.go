package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInitializeProtocolVersionNegotiation(t *testing.T) {
	cases := []struct {
		name      string
		requested string
		want      string
	}{
		{name: "latest supported", requested: "2025-03-26", want: "2025-03-26"},
		{name: "older supported", requested: "2024-11-05", want: "2024-11-05"},
		{name: "unknown future version falls back to latest", requested: "2099-12-31", want: LatestProtocolVersion},
		{name: "invalid version falls back to latest", requested: "not-a-version", want: LatestProtocolVersion},
		{name: "empty version falls back to latest", requested: "", want: LatestProtocolVersion},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer("tether", "0.2.0")
			req := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "initialize",
				"params":  map[string]any{"protocolVersion": tc.requested},
			}
			line, _ := json.Marshal(req)
			var out bytes.Buffer
			if err := srv.Serve(context.Background(), strings.NewReader(string(line)+"\n"), &out); err != nil {
				t.Fatalf("Serve error: %v", err)
			}
			var resp struct {
				Result struct {
					ProtocolVersion string `json:"protocolVersion"`
				} `json:"result"`
			}
			if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
				t.Fatalf("Unmarshal response failed: %v (%s)", err, out.String())
			}
			if resp.Result.ProtocolVersion != tc.want {
				t.Fatalf("requested %q: got protocolVersion %q, want %q", tc.requested, resp.Result.ProtocolVersion, tc.want)
			}
		})
	}
}

func TestConcurrentToolsCallExecution(t *testing.T) {
	srv := NewServer("Workbench", "test")

	// Barrier proves call 1 and call 2 run concurrently; serial execution would deadlock.
	var mu sync.Mutex
	started := 0
	bothStarted := make(chan struct{})

	srv.RegisterTool(ToolDefinition{Name: "barrier_tool", Description: "test"}, func(ctx context.Context, args map[string]any) CallToolResult {
		mu.Lock()
		started++
		if started == 2 {
			close(bothStarted)
		}
		mu.Unlock()

		select {
		case <-bothStarted:
			return TextResult("concurrent-ok")
		case <-time.After(2 * time.Second):
			return ErrorResult("timed out waiting for concurrent peer")
		}
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"barrier_tool","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"barrier_tool","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d: %s", len(lines), out.String())
	}
	for _, l := range lines {
		if !strings.Contains(l, "concurrent-ok") {
			t.Fatalf("expected concurrent-ok in response, got: %s", l)
		}
	}
}

func TestNotificationsCancelledInterruptsInflightCall(t *testing.T) {
	srv := NewServer("Workbench", "test")

	startedCh := make(chan struct{})
	cancelledCh := make(chan struct{})

	srv.RegisterTool(ToolDefinition{Name: "slow_tool", Description: "test"}, func(ctx context.Context, args map[string]any) CallToolResult {
		close(startedCh)
		<-ctx.Done()
		close(cancelledCh)
		return ErrorResult("cancelled")
	})

	pr, pw := io.Pipe()
	var out bytes.Buffer
	doneServe := make(chan error, 1)
	go func() {
		doneServe <- srv.Serve(context.Background(), pr, &out)
	}()

	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"slow_tool","arguments":{}}}`+"\n")
	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("slow_tool did not start in time")
	}

	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":10,"reason":"user cancelled"}}`+"\n")
	select {
	case <-cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("slow_tool context was not cancelled by notifications/cancelled")
	}

	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":11,"method":"ping"}`+"\n")
	_ = pw.Close()

	if err := <-doneServe; err != nil {
		t.Fatalf("Serve error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":11`) {
		t.Fatalf("expected only ping response (id 11) and no response for cancelled id 10, got: %s", out.String())
	}
}
