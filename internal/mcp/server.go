package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// SupportedProtocolVersions lists MCP protocol versions supported by this server,
// ordered from newest to oldest.
var SupportedProtocolVersions = []string{"2025-03-26", "2024-11-05"}

// LatestProtocolVersion is returned when the client requests an unsupported or empty version.
const LatestProtocolVersion = "2025-03-26"

func negotiateProtocolVersion(requested string) string {
	for _, v := range SupportedProtocolVersions {
		if requested == v {
			return v
		}
	}
	return LatestProtocolVersion
}

// ContentItem represents a single MCP tool result content block.
type ContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// CallToolResult matches the MCP CallToolResult structure.
type CallToolResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// TextResult creates a successful single-text tool result.
func TextResult(text string) CallToolResult {
	return CallToolResult{
		Content: []ContentItem{{Type: "text", Text: text}},
	}
}

// ErrorResult creates an error single-text tool result.
func ErrorResult(msg string) CallToolResult {
	return CallToolResult{
		IsError: true,
		Content: []ContentItem{{Type: "text", Text: msg}},
	}
}

// ToolAnnotations conveys tool safety metadata to MCP clients.
type ToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// ToolDefinition describes a single MCP tool exposed via tools/list.
type ToolDefinition struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
}

// ToolHandler handles a tools/call invocation.
type ToolHandler func(ctx context.Context, args map[string]any) CallToolResult

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type inflightCall struct {
	cancel    context.CancelFunc
	cancelled atomic.Bool
}

// Server is a zero-dependency MCP stdio JSON-RPC 2.0 server with concurrent tools/call
// execution and notifications/cancelled support.
type Server struct {
	name    string
	version string

	mu       sync.RWMutex
	tools    []ToolDefinition
	handlers map[string]ToolHandler

	inflightMu sync.Mutex
	inflight   map[string]*inflightCall

	writeMu sync.Mutex
}

// NewServer creates a new MCP stdio server instance.
func NewServer(name, version string) *Server {
	return &Server{
		name:     name,
		version:  version,
		handlers: make(map[string]ToolHandler),
		inflight: make(map[string]*inflightCall),
	}
}

// RegisterTool adds a tool definition and handler.
func (s *Server) RegisterTool(def ToolDefinition, handler ToolHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools = append(s.tools, def)
	s.handlers[def.Name] = handler
}

func canonicalIDKey(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	return string(trimmed)
}

func (s *Server) cancelInflight(params json.RawMessage) {
	if len(params) == 0 {
		return
	}
	var cancelParams struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(params, &cancelParams); err != nil {
		return
	}
	key := canonicalIDKey(cancelParams.RequestID)
	if key == "" {
		return
	}
	s.inflightMu.Lock()
	call, ok := s.inflight[key]
	s.inflightMu.Unlock()
	if ok && call != nil {
		call.cancelled.Store(true)
		call.cancel()
	}
}

// Serve runs the JSON-RPC 2.0 loop over r (stdin) and w (stdout) until EOF or context cancellation.
// tools/call requests execute concurrently in separate goroutines so parallel tool calls do not block
// each other and notifications/cancelled can interrupt in-flight work.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Support up to 16 MB JSON-RPC messages (e.g. large text files or snapshots).
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 16*1024*1024)

	var wg sync.WaitGroup
	defer wg.Wait()

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = s.send(w, rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: fmt.Sprintf("Parse error: %v", err)},
			})
			continue
		}

		if req.Method == "notifications/cancelled" {
			s.cancelInflight(req.Params)
			continue
		}

		// Notifications have no ID and must not receive a response.
		idKey := canonicalIDKey(req.ID)
		isNotification := idKey == ""

		if req.Method == "tools/call" && !isNotification {
			// Copy raw slices because scanner reuses its internal buffer on the next Scan().
			reqCopy := rpcRequest{
				JSONRPC: req.JSONRPC,
				ID:      append(json.RawMessage(nil), req.ID...),
				Method:  req.Method,
				Params:  append(json.RawMessage(nil), req.Params...),
			}
			callCtx, cancel := context.WithCancel(ctx)
			entry := &inflightCall{cancel: cancel}
			s.inflightMu.Lock()
			s.inflight[idKey] = entry
			s.inflightMu.Unlock()

			wg.Add(1)
			go func(r rpcRequest, key string, e *inflightCall) {
				defer wg.Done()
				defer func() {
					e.cancel()
					s.inflightMu.Lock()
					if cur, ok := s.inflight[key]; ok && cur == e {
						delete(s.inflight, key)
					}
					s.inflightMu.Unlock()
				}()

				resp := s.handleRequest(callCtx, r)
				// Per MCP cancellation spec, do not send a response if explicitly cancelled by client.
				if e.cancelled.Load() {
					return
				}
				if resp != nil {
					_ = s.send(w, *resp)
				}
			}(reqCopy, idKey, entry)
			continue
		}

		resp := s.handleRequest(ctx, req)
		if !isNotification && resp != nil {
			if err := s.send(w, *resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) *rpcResponse {
	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &initParams)
		}
		protocolVersion := negotiateProtocolVersion(initParams.ProtocolVersion)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    s.name,
					"version": s.version,
				},
			},
		}

	case "notifications/initialized", "notifications/cancelled":
		return nil

	case "ping":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		s.mu.RLock()
		toolsCopy := make([]ToolDefinition, len(s.tools))
		copy(toolsCopy, s.tools)
		s.mu.RUnlock()
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolsCopy,
			},
		}

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: fmt.Sprintf("Invalid params: %v", err)},
			}
		}
		s.mu.RLock()
		handler, ok := s.handlers[params.Name]
		s.mu.RUnlock()
		if !ok {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: fmt.Sprintf("Unknown tool: %s", params.Name)},
			}
		}
		if params.Arguments == nil {
			params.Arguments = map[string]any{}
		}
		result := handler(ctx, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  result,
		}

	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		}
	}
}

func (s *Server) send(w io.Writer, resp rpcResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = w.Write(data)
	return err
}
