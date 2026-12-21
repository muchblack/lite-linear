package auth_test

import (
	"github.com/muchblack/lite-linear/internal/auth"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiterIndependentIPs(t *testing.T) {
	l := auth.NewLimiter(2)
	now := time.Now()
	started, release := make(chan struct{}), make(chan struct{})
	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(firstDone)
		l.Attempt("first", now, func() bool { close(started); <-release; return false })
	}()
	defer func() { close(release); <-firstDone; <-secondDone }()
	<-started
	go func() {
		defer close(secondDone)
		l.Attempt("second", now, func() bool { return false })
	}()
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("different IP blocked behind another IP's verifier")
	}
}

func TestLimiterConcurrentAttempts(t *testing.T) {
	l := auth.NewLimiter(2)
	now := time.Now()
	var calls atomic.Int32
	var wg sync.WaitGroup
	start, release := make(chan struct{}), make(chan struct{})
	entered := make(chan struct{}, 1)
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			<-start
			l.Attempt("same", now, func() bool {
				if calls.Add(1) == 1 {
					entered <- struct{}{}
				}
				<-release
				return false
			})
		})
	}
	close(start)
	<-entered
	close(release)
	wg.Wait()
	ok, retry := l.Attempt("same", now.Add(time.Minute), func() bool { calls.Add(1); return true })
	if ok || retry != 14*time.Minute || calls.Load() != 5 {
		t.Fatalf("concurrent limit: ok=%v retry=%v calls=%d", ok, retry, calls.Load())
	}
}

func TestLimiterSuccessClearsCounter(t *testing.T) {
	l := auth.NewLimiter(2)
	now := time.Now()
	for i := 0; i < 4; i++ {
		l.Attempt("same", now, func() bool { return false })
	}
	ok, retry := l.Attempt("same", now, func() bool { return true })
	if !ok || retry != 0 {
		t.Fatalf("success rejected: %v %v", ok, retry)
	}
	for i := 0; i < 5; i++ {
		called := false
		ok, retry = l.Attempt("same", now, func() bool { called = true; return false })
		if ok || retry != 0 || !called {
			t.Fatal("successful verification did not clear the counter")
		}
	}
	ok, retry = l.Attempt("same", now, func() bool { t.Error("limited attempt ran verifier"); return true })
	if ok || retry != 15*time.Minute {
		t.Fatalf("sixth attempt: %v %v", ok, retry)
	}
}

func TestLimiterCapacity(t *testing.T) {
	base := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for _, expired := range []bool{false, true} {
		l := auth.NewLimiter(2)
		fail := func(ip string, now time.Time) {
			for i := 0; i < 5; i++ {
				l.Attempt(ip, now, func() bool { return false })
			}
		}
		fail("old", base)
		fail("new", base.Add(time.Minute))
		now := base.Add(2 * time.Minute)
		if expired {
			now = base.Add(15 * time.Minute)
		}
		fail("third", now)
		called := false
		ok, retry := l.Attempt("old", now, func() bool { called = true; return true })
		if !ok || retry != 0 || !called {
			t.Fatal("oldest/expired entry not evicted")
		}
		called = false
		ok, retry = l.Attempt("new", now, func() bool { called = true; return true })
		if ok || retry <= 0 || called {
			t.Fatal("live entry was evicted or verifier ran while limited")
		}
	}
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct{ remote, xff, want string }{
		{"127.0.0.1:1", "192.0.2.1, invalid", "127.0.0.1"},
		{"[::1]:1", "192.0.2.1, 2001:db8::1", "2001:db8::1"},
		{"192.0.2.2:1", "192.0.2.1", "192.0.2.2"},
		{"127.0.0.1:1", "192.0.2.1, ", "127.0.0.1"},
	} {
		if got := auth.ClientIP(tc.remote, tc.xff); got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
}
