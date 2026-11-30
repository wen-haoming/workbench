package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"tether/internal/audit"
	"tether/internal/config"
)

func newBoundaryDispatcher(t *testing.T, fullAccess bool) (*Dispatcher, string, string) {
	t.Helper()
	dir := t.TempDir()
	logFile := filepath.Join(dir, "audit.log")
	cfg := &config.AppConfig{
		RootDir:             dir,
		LogFile:             logFile,
		AllowedDirectories:  []string{dir},
		WritableDirectories: []string{dir},
		MaxReadBytes:        1024 * 1024,
		Tasks: map[string]config.TaskConfig{
			"echo-ok": {
				Description: "echo test",
				Command:     "/bin/sh",
				Args:        []string{"-c", "printf 'hello-task'"},
				Cwd:         dir,
				TimeoutMs:   5000,
			},
			"sleep-timeout": {
				Description: "timeout test",
				Command:     "/bin/sh",
				Args:        []string{"-c", "sleep 2"},
				Cwd:         dir,
				TimeoutMs:   120,
			},
		},
		Permissions: config.PermissionsConfig{
			FullAccess: fullAccess,
		},
	}
	logger, err := audit.New(logFile)
	if err != nil {
		t.Fatalf("audit.New: %v", err)
	}
	return NewDispatcher(cfg, logger), dir, logFile
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestHTTPRequestCapabilitiesAndBoundaries(t *testing.T) {
	prevTransport := httpTransportOverride
	httpTransportOverride = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/echo":
			bodyBytes, _ := json.Marshal(map[string]any{
				"method": r.Method,
				"token":  r.Header.Get("X-Test-Header"),
				"auth":   r.Header.Get("Authorization"),
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(string(bodyBytes))),
				Request:    r,
			}, nil
		case "/large":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader(strings.Repeat("A", 2000))),
				Request:    r,
			}, nil
		case "/slow":
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(300 * time.Millisecond):
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("late")),
					Request:    r,
				}, nil
			}
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    r,
			}, nil
		}
	})
	defer func() { httpTransportOverride = prevTransport }()

	d, _, logFile := newBoundaryDispatcher(t, false)
	ctx := context.Background()

	// 1. POST with custom & sensitive headers -> verifies status, body, and audit redaction
	res := d.Execute(ctx, map[string]any{
		"operation": "http_request",
		"url":       "https://mock.local/echo",
		"method":    "POST",
		"headers": map[string]any{
			"X-Test-Header": "ok-123",
			"Authorization": "Bearer super-secret-token",
		},
		"body": `{"ping":true}`,
	})
	if res.IsError {
		t.Fatalf("expected POST success, got error: %s", res.Content[0].Text)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &payload); err != nil {
		t.Fatalf("invalid compact JSON: %v", err)
	}
	if int(payload["status"].(float64)) != 200 {
		t.Fatalf("expected status 200, got %v", payload["status"])
	}
	if !strings.Contains(payload["body"].(string), `"method":"POST"`) {
		t.Fatalf("expected echoed POST method, got %s", payload["body"])
	}
	logBytes, _ := os.ReadFile(logFile)
	if strings.Contains(string(logBytes), "super-secret-token") {
		t.Fatalf("sensitive Authorization header leaked into audit log!")
	}
	if !strings.Contains(string(logBytes), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in audit log")
	}

	// 2. Truncation boundary via maxBytes
	resTrunc := d.Execute(ctx, map[string]any{
		"operation": "http_request",
		"url":       "https://mock.local/large",
		"maxBytes":  100,
	})
	if resTrunc.IsError {
		t.Fatalf("expected large response success, got error: %s", resTrunc.Content[0].Text)
	}
	var truncPayload map[string]any
	_ = json.Unmarshal([]byte(resTrunc.Content[0].Text), &truncPayload)
	if truncPayload["truncated"] != true || len(truncPayload["body"].(string)) != 100 {
		t.Fatalf("expected truncated=true and len=100, got %+v", truncPayload)
	}

	// 3. Timeout boundary
	resTimeout := d.Execute(ctx, map[string]any{
		"operation": "http_request",
		"url":       "https://mock.local/slow",
		"timeoutMs": 50,
	})
	if !resTimeout.IsError || !strings.Contains(resTimeout.Content[0].Text, "超时") {
		t.Fatalf("expected timeout error, got %+v", resTimeout)
	}

	// 4. Reject non-HTTP scheme (e.g. file://)
	resScheme := d.Execute(ctx, map[string]any{
		"operation": "http_request",
		"url":       "file:///etc/passwd",
	})
	if !resScheme.IsError {
		t.Fatalf("expected file:// scheme rejection")
	}
}

func TestTasksAndCommandsBoundaries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	d, dir, _ := newBoundaryDispatcher(t, true)
	ctx := context.Background()

	// 1. Registered task success & compact JSON
	res := d.Execute(ctx, map[string]any{"operation": "run_task", "taskName": "echo-ok"})
	if res.IsError {
		t.Fatalf("run_task failed: %s", res.Content[0].Text)
	}
	if strings.Contains(res.Content[0].Text, "\n  ") {
		t.Fatalf("expected compact JSON for run_task, got indented: %s", res.Content[0].Text)
	}

	// 2. Registered task timeout
	resTO := d.Execute(ctx, map[string]any{"operation": "run_task", "taskName": "sleep-timeout"})
	if !resTO.IsError || !strings.Contains(resTO.Content[0].Text, "超时") {
		t.Fatalf("expected task timeout error, got: %+v", resTO)
	}

	// 3. run_command timeout sets timedOut=true
	resCmdTO := d.Execute(ctx, map[string]any{
		"operation": "run_command",
		"command":   "sleep 2",
		"cwd":       dir,
		"timeoutMs": 120,
	})
	if !resCmdTO.IsError {
		t.Fatalf("expected run_command timeout error")
	}
	var cmdPayload map[string]any
	if err := json.Unmarshal([]byte(resCmdTO.Content[0].Text), &cmdPayload); err != nil {
		t.Fatalf("invalid json from timed-out run_command: %v", err)
	}
	if cmdPayload["timedOut"] != true {
		t.Fatalf("expected timedOut=true, got %+v", cmdPayload)
	}

	// 4. limitedBuffer bounds memory and marks truncated
	lb := newLimitedBuffer(10)
	_, _ = lb.Write([]byte("123456789012345"))
	if !lb.truncated || lb.String() != "1234567890" {
		t.Fatalf("limitedBuffer failed: truncated=%v str=%q", lb.truncated, lb.String())
	}
}

func TestBrowserUTF8SafeTruncationAndCompactJSON(t *testing.T) {
	// Construct a valid JSON payload with >24000 Chinese runes (72000+ bytes)
	hugeCN := strings.Repeat("中文快照测试", 5000)
	rawJSON, _ := json.Marshal(browserPayload{
		Backend:   "ego lite",
		Ownership: "agent",
		Title:     "测试页面",
		URL:       "https://example.com",
		Snapshot:  hugeCN,
	})

	res, isErr := formatBrowserResult("11111111-1111-1111-1111-111111111111", string(rawJSON))
	if isErr || res.IsError {
		t.Fatalf("unexpected error: %+v", res)
	}
	text := res.Content[0].Text
	if !utf8.ValidString(text) {
		t.Fatalf("output contains invalid UTF-8 bytes after truncation")
	}
	body := strings.TrimPrefix(text, "[ego lite]\n")
	var parsed browserPayload
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("truncated browser output is no longer valid JSON: %v", err)
	}
	if !strings.Contains(parsed.Snapshot, "输出已截断") {
		t.Fatalf("expected truncation marker in snapshot")
	}
}

func TestListFilesCompactAndSize(t *testing.T) {
	d, dir, _ := newBoundaryDispatcher(t, false)
	sample := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(sample, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := d.Execute(context.Background(), map[string]any{
		"operation":     "list_allowed_files",
		"directoryPath": dir,
	})
	if res.IsError {
		t.Fatalf("list_allowed_files failed: %s", res.Content[0].Text)
	}
	var entries []fileEntry
	if err := json.Unmarshal([]byte(res.Content[0].Text), &entries); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Name == "sample.txt" && e.Size == 5 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected sample.txt with size=5 in %+v", entries)
	}
}
