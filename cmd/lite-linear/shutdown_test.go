package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// net.Pipe exercises the real HTTP server without requiring a TCP port.
type shutdownListener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func (l *shutdownListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case c := <-l.connections:
		return c, nil
	}
}
func (l *shutdownListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *shutdownListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

type shutdownConn struct {
	net.Conn
	writing chan struct{}
	once    sync.Once
}

func (c *shutdownConn) Write(p []byte) (int, error) {
	c.once.Do(func() { close(c.writing) })
	return c.Conn.Write(p)
}

func awaitShutdown(t *testing.T, ch <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func TestServeShutdown(t *testing.T) {
	testServeShutdown(t, false)
}

func TestServeShutdownDeadline(t *testing.T) {
	testServeShutdown(t, true)
}

func testServeShutdown(t *testing.T, deadline bool) {
	t.Helper()
	dir := t.TempDir()
	database := filepath.Join(dir, "data.db")
	path := writeConfig(t, dir, map[string]any{
		"database_path": database, "backup_dir": dir,
		"public_origin": "https://example.test", "password_hash": "$2b$" + strings.Repeat("x", 56),
	})
	l := &shutdownListener{connections: make(chan net.Conn), closed: make(chan struct{})}
	defer l.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var stderr bytes.Buffer
	finished := make(chan int, 1)
	timeout := time.Second
	if deadline {
		timeout = 50 * time.Millisecond
	}
	go func() {
		finished <- runWithStop(ctx, []string{"serve", "--config", path}, io.Discard, &stderr,
			func(string, string) (net.Listener, error) { return l, nil }, timeout)
	}()
	server, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	conn := &shutdownConn{Conn: server, writing: make(chan struct{})}
	select {
	case l.connections <- conn:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not accept connection")
	}
	if _, err := io.WriteString(client, "GET /healthz HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	awaitShutdown(t, conn.writing, "in-flight response")
	stop()
	awaitShutdown(t, l.closed, "listener shutdown")
	if _, err := l.Accept(); err != net.ErrClosed {
		t.Fatalf("listener still accepting: %v", err)
	}
	select {
	case code := <-finished:
		t.Fatalf("serve returned before in-flight response finished: %d", code)
	default:
	}
	if _, err := os.Stat(database + "-wal"); err != nil {
		t.Fatalf("DB closed before response drained: %v", err)
	}
	if !deadline {
		response, err := http.ReadResponse(bufio.NewReader(client), nil)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatal(response.Status)
		}
		if _, err := io.Copy(io.Discard, response.Body); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}
	select {
	case code := <-finished:
		want := 0
		if deadline {
			want = 1
		}
		if code != want || !strings.Contains(stderr.String(), "shutdown") {
			t.Fatalf("exit=%d logs=%s", code, &stderr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not stop")
	}
	if deadline {
		client.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		b := make([]byte, 1)
		if _, err := client.Read(b); err != io.EOF {
			t.Fatalf("deadline did not force-close connection: %v", err)
		}
		if !strings.Contains(stderr.String(), "deadline") {
			t.Fatalf("deadline not logged: %s", &stderr)
		}
	}
	if _, err := os.Stat(database + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("DB not closed: %v", err)
	}
	// A joined scheduler cannot retain its lock or temporary snapshot after return.
	if temps, _ := filepath.Glob(filepath.Join(dir, ".backup-*")); len(temps) != 0 {
		t.Fatalf("backup still running: %v", temps)
	}
}
