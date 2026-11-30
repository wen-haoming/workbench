package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Entry represents a single JSONL audit log record.
type Entry struct {
	Timestamp  string         `json:"timestamp"`
	Tool       string         `json:"tool"`
	Args       map[string]any `json:"args"`
	OK         bool           `json:"ok"`
	DurationMs int64          `json:"durationMs"`
	Error      string         `json:"error,omitempty"`
}

// Logger writes append-only JSONL audit records safely across goroutines.
type Logger struct {
	path string
	mu   sync.Mutex
}

// New creates an audit logger and ensures its parent directory exists.
func New(logFilePath string) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(logFilePath), 0o700); err != nil {
		return nil, err
	}
	return &Logger{path: logFilePath}, nil
}

var sensitiveKeys = map[string]bool{
	"text":       true,
	"password":   true,
	"secret":     true,
	"token":      true,
	"data":       true,
	"image":      true,
	"screenshot": true,
	"value":      true,
}

func sanitizeValue(key string, val any) any {
	lower := strings.ToLower(key)
	if sensitiveKeys[lower] {
		switch v := val.(type) {
		case string:
			return fmt.Sprintf("[REDACTED len=%d]", len(v))
		default:
			return "[REDACTED]"
		}
	}
	switch v := val.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, sub := range v {
			out[k] = sanitizeValue(k, sub)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = sanitizeValue(key, item)
		}
		return out
	default:
		return val
	}
}

func sanitizeArgs(args map[string]any) map[string]any {
	if args == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = sanitizeValue(k, v)
	}
	return out
}

// Log appends a structured audit entry to the JSONL file, redacting sensitive inputs and screenshots.
func (l *Logger) Log(tool string, args map[string]any, ok bool, start time.Time, errMsg string) {
	if l == nil {
		return
	}
	rec := Entry{
		Timestamp:  time.Now().UTC().Format(time.RFC3339Nano),
		Tool:       tool,
		Args:       sanitizeArgs(args),
		OK:         ok,
		DurationMs: time.Since(start).Milliseconds(),
		Error:      errMsg,
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	data = append(data, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(data)
}
