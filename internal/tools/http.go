package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"tether/internal/mcp"
)

const (
	defaultHTTPTimeoutMs = 15000
	maxHTTPTimeoutMs     = 60000
	defaultHTTPMaxBytes  = 65536
	maxHTTPMaxBytes      = 524288
)

// httpTransportOverride allows unit tests to run offline without binding a local socket.
var httpTransportOverride http.RoundTripper

var allowedHTTPMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}

func isSensitiveHeader(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	return lk == "authorization" || lk == "cookie" || lk == "set-cookie" ||
		lk == "x-api-key" || lk == "proxy-authorization" ||
		strings.Contains(lk, "token") || strings.Contains(lk, "secret")
}

func redactHeadersForAudit(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		if isSensitiveHeader(k) {
			out[k] = "[REDACTED]"
		} else {
			out[k] = v
		}
	}
	return out
}

func (d *Dispatcher) httpRequest(ctx context.Context, rawURL, method string, headers map[string]string, body string, timeoutMs, maxBytes int) mcp.CallToolResult {
	start := time.Now()
	if method == "" {
		method = "GET"
	} else {
		method = strings.ToUpper(strings.TrimSpace(method))
	}
	if timeoutMs <= 0 {
		timeoutMs = defaultHTTPTimeoutMs
	}
	if timeoutMs > maxHTTPTimeoutMs {
		timeoutMs = maxHTTPTimeoutMs
	}
	if maxBytes <= 0 {
		maxBytes = defaultHTTPMaxBytes
	}
	if maxBytes > maxHTTPMaxBytes {
		maxBytes = maxHTTPMaxBytes
	}

	auditArgs := map[string]any{
		"url":       rawURL,
		"method":    method,
		"timeoutMs": timeoutMs,
		"maxBytes":  maxBytes,
		"bodyBytes": len(body),
	}
	if len(headers) > 0 {
		auditArgs["headers"] = redactHeadersForAudit(headers)
	}

	if !slices.Contains(allowedHTTPMethods, method) {
		msg := fmt.Sprintf("不支持的 HTTP 方法: %s（支持 %s）", method, strings.Join(allowedHTTPMethods, "/"))
		d.audit.Log("http_request", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		msg := "请求地址必须是有效的 HTTP 或 HTTPS URL。"
		d.audit.Log("http_request", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, u.String(), bodyReader)
	if err != nil {
		d.audit.Log("http_request", auditArgs, false, start, err.Error())
		return mcp.ErrorResult(fmt.Sprintf("构造 HTTP 请求失败: %v", err))
	}

	hasUA := false
	for k, v := range headers {
		if strings.EqualFold(k, "User-Agent") {
			hasUA = true
		}
		req.Header.Set(k, v)
	}
	if !hasUA {
		req.Header.Set("User-Agent", "Workbench-HTTP/1.0")
	}

	client := &http.Client{
		Timeout:   time.Duration(timeoutMs) * time.Millisecond,
		Transport: httpTransportOverride,
	}
	resp, err := client.Do(req)
	if err != nil {
		msg := fmt.Sprintf("HTTP 请求失败: %v", err)
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("HTTP 请求超时（>%dms）: %s", timeoutMs, u.String())
		}
		d.audit.Log("http_request", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, int64(maxBytes)+1)
	rawBytes, readErr := io.ReadAll(limited)
	if readErr != nil {
		msg := fmt.Sprintf("读取 HTTP 响应失败: %v", readErr)
		d.audit.Log("http_request", auditArgs, false, start, msg)
		return mcp.ErrorResult(msg)
	}

	truncated := false
	if len(rawBytes) > maxBytes {
		truncated = true
		rawBytes = rawBytes[:maxBytes]
	}

	durationMs := time.Since(start).Milliseconds()
	payload := map[string]any{
		"url":         resp.Request.URL.String(),
		"method":      method,
		"status":      resp.StatusCode,
		"contentType": resp.Header.Get("Content-Type"),
		"body":        string(rawBytes),
		"truncated":   truncated,
		"durationMs":  durationMs,
	}
	out, _ := json.Marshal(payload)

	auditArgs["status"] = resp.StatusCode
	auditArgs["truncated"] = truncated
	d.audit.Log("http_request", auditArgs, true, start, "")
	return mcp.TextResult(string(out))
}
