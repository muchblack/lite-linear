package auth

import (
	"net"
	"strings"
	"sync"
	"time"
)

func ClientIP(remote, forwarded string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() && forwarded != "" {
		parts := strings.Split(forwarded, ",")
		if forwardedIP := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); forwardedIP != nil {
			return forwardedIP.String()
		}
	}
	if ip != nil {
		return ip.String()
	}
	return host
}

type window struct {
	start    time.Time
	failures int
}
type Limiter struct {
	mu       sync.Mutex
	entries  map[string]*window
	inflight map[string]*ipLock
	capacity int
}

type ipLock struct {
	mu    sync.Mutex
	users int
}

func NewLimiter(capacity int) *Limiter {
	if capacity <= 0 {
		capacity = 10000
	}
	return &Limiter{entries: make(map[string]*window), inflight: make(map[string]*ipLock), capacity: capacity}
}

// Serialize only the same IP; bcrypt never holds the shared counter lock.
func (l *Limiter) Attempt(ip string, now time.Time, verify func() bool) (bool, time.Duration) {
	unlock := l.lockIP(ip)
	defer unlock()
	l.mu.Lock()
	w := l.entries[ip]
	if w != nil && !now.Before(w.start.Add(15*time.Minute)) {
		delete(l.entries, ip)
		w = nil
	}
	if w != nil && w.failures >= 5 {
		l.mu.Unlock()
		return false, w.start.Add(15 * time.Minute).Sub(now)
	}
	l.mu.Unlock()
	valid := verify()
	l.mu.Lock()
	defer l.mu.Unlock()
	if valid {
		delete(l.entries, ip)
		return true, 0
	}
	w = l.entries[ip]
	if w == nil {
		l.makeRoom(now)
		w = &window{start: now}
		l.entries[ip] = w
	}
	w.failures++
	return false, 0
}

func (l *Limiter) lockIP(ip string) func() {
	l.mu.Lock()
	lock := l.inflight[ip]
	if lock == nil {
		lock = &ipLock{}
		l.inflight[ip] = lock
	}
	lock.users++
	l.mu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		l.mu.Lock()
		lock.users--
		if lock.users == 0 {
			delete(l.inflight, ip)
		}
		l.mu.Unlock()
	}
}

// makeRoom is called with mu held before inserting a new window.
func (l *Limiter) makeRoom(now time.Time) {
	if len(l.entries) < l.capacity {
		return
	}
	for key, entry := range l.entries {
		if !now.Before(entry.start.Add(15 * time.Minute)) {
			delete(l.entries, key)
		}
	}
	if len(l.entries) < l.capacity {
		return
	}
	oldest := ""
	var start time.Time
	for key, entry := range l.entries {
		if start.IsZero() || entry.start.Before(start) {
			oldest, start = key, entry.start
		}
	}
	delete(l.entries, oldest)
}
