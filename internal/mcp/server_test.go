package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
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
