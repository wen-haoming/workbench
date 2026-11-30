package browser

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func readServerMaskedFrame(r *bufio.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return nil, err
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return payload, nil
}

func writeServerUnmaskedFrame(w io.Writer, payload []byte) error {
	header := []byte{0x81}
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, byte(n))
	case n <= 65535:
		header = append(header, 126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		header = append(header, 127)
		header = append(header, ext[:]...)
	}
	if _, err := w.Write(header); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func TestCDPNativeDomainsOverInMemoryPipe(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		br := bufio.NewReader(serverConn)
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		accept := computeAcceptKey(req.Header.Get("Sec-WebSocket-Key"))
		_, _ = fmt.Fprintf(serverConn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)

		for {
			raw, err := readServerMaskedFrame(br)
			if err != nil {
				return
			}
			var msg struct {
				ID     int64          `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				return
			}

			// Emit async event first to confirm client skips unsolicited events
			_ = writeServerUnmaskedFrame(serverConn, []byte(`{"method":"Page.loadEventFired","params":{}}`))

			var reply map[string]any
			switch msg.Method {
			case "Accessibility.getFullAXTree":
				reply = map[string]any{
					"id": msg.ID,
					"result": map[string]any{
						"nodes": []map[string]any{
							{"role": map[string]any{"value": "RootWebArea"}, "name": map[string]any{"value": "CDP Native Page"}},
							{"role": map[string]any{"value": "button"}, "name": map[string]any{"value": "Submit"}, "backendDOMNodeId": 101},
							{"role": map[string]any{"value": "textbox"}, "name": map[string]any{"value": "Search"}, "backendDOMNodeId": 102},
							{"role": map[string]any{"value": "StaticText"}, "name": map[string]any{"value": "Hello Native CDP"}},
						},
					},
				}
			case "Page.getNavigationHistory":
				reply = map[string]any{
					"id": msg.ID,
					"result": map[string]any{
						"currentIndex": 0,
						"entries":      []map[string]any{{"url": "https://example.com/native", "title": "CDP Native Page"}},
					},
				}
			case "DOM.getBoxModel":
				reply = map[string]any{
					"id": msg.ID,
					"result": map[string]any{
						"model": map[string]any{
							"content": []float64{10, 20, 110, 20, 110, 60, 10, 60},
						},
					},
				}
			default:
				reply = map[string]any{"id": msg.ID, "result": map[string]any{}}
			}
			out, _ := json.Marshal(reply)
			_ = writeServerUnmaskedFrame(serverConn, out)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	u, _ := url.Parse("ws://127.0.0.1:9222/devtools/page/test-1")
	ws, err := handshakeWS(ctx, clientConn, u)
	if err != nil {
		t.Fatalf("handshakeWS failed: %v", err)
	}
	cdp := &CDPClient{ws: ws}

	snap, err := cdp.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Title != "CDP Native Page" || snap.URL != "https://example.com/native" {
		t.Fatalf("unexpected page metadata: %+v", snap)
	}
	if snap.Refs["@e1"] != 101 || snap.Refs["@e2"] != 102 {
		t.Fatalf("unexpected refs map: %+v", snap.Refs)
	}
	if !strings.Contains(snap.Snapshot, "@e1 [button] Submit") || !strings.Contains(snap.Snapshot, "Hello Native CDP") {
		t.Fatalf("unexpected snapshot body: %s", snap.Snapshot)
	}
	if err := cdp.ClickBackendNode(ctx, snap.Refs["@e1"]); err != nil {
		t.Fatalf("ClickBackendNode failed: %v", err)
	}
	if err := cdp.FillBackendNode(ctx, snap.Refs["@e2"], "hello"); err != nil {
		t.Fatalf("FillBackendNode failed: %v", err)
	}
	if err := cdp.PressKey(ctx, snap.Refs["@e2"], "Enter"); err != nil {
		t.Fatalf("PressKey failed: %v", err)
	}
}
