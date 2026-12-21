package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A protocol 2026-07-28 MCP client (claude-code) keeps a POST
// subscriptions/listen SSE stream open indefinitely. Shutdown must end it
// instead of waiting for the deadline.
func TestServeShutdownEndsMCPListenStream(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, map[string]any{
		"database_path": filepath.Join(dir, "data.db"), "backup_dir": dir,
		"public_origin": "https://example.test", "password_hash": "$2b$" + strings.Repeat("x", 56),
		"api_tokens": []map[string]string{{"name": "ci", "digest": fmt.Sprintf("%x", sha256.Sum256([]byte("api-secret")))}},
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var stderr bytes.Buffer
	finished := make(chan int, 1)
	go func() {
		finished <- runWithStop(ctx, []string{"serve", "--config", path}, io.Discard, &stderr,
			func(string, string) (net.Listener, error) { return l, nil }, 2*time.Second)
	}()

	body := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}},"notifications":{"toolsListChanged":true}}}`
	req, err := http.NewRequest("POST", "http://"+l.Addr().String()+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "example.test"
	req.Header.Set("Authorization", "Bearer api-secret")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("listen stream not opened: %s %s", resp.Status, b)
	}
	// Wait for the acknowledgement so the stream is known to be live.
	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended before ack: %v", err)
		}
		if strings.Contains(line, "subscriptions/acknowledged") {
			break
		}
	}
	go io.Copy(io.Discard, r)

	start := time.Now()
	stop()
	select {
	case code := <-finished:
		if code != 0 || !strings.Contains(stderr.String(), "shutdown complete") {
			t.Fatalf("exit=%d after %v logs=%s", code, time.Since(start), &stderr)
		}
		if d := time.Since(start); d > time.Second {
			t.Fatalf("shutdown took %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop")
	}
}
