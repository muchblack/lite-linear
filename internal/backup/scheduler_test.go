package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScheduler(t *testing.T) {
	for _, hour := range []int{1, 2, 23} {
		now := time.Date(2026, 11, 30, hour, 0, 0, 0, time.UTC)
		if hour == 1 {
			now = now.Add(59 * time.Minute)
		}
		want := time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
		if hour >= 2 {
			want = want.AddDate(0, 0, 1)
		}
		if got := NextRun(now.In(time.FixedZone("offset", -5*3600))); !got.Equal(want) {
			t.Fatalf("next(%s)=%s want %s", now, got, want)
		}
	}
	for _, mode := range []string{"catchup", "present", "failure"} {
		t.Run(mode, func(t *testing.T) {
			r := runner(t)
			calls := 0
			if mode == "present" {
				os.WriteFile(filepath.Join(r.Dir, "data-2026-11-30.db"), []byte("existing"), 0600)
			}
			r.Check = func(ctx context.Context, path string) (int, error) {
				calls++
				if mode == "failure" {
					return 0, errors.New("failed verification")
				}
				return Verify(ctx, path)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waits := 0
			r.Schedule(ctx, func(ctx context.Context, d time.Duration) bool {
				waits++
				if d <= 0 {
					t.Fatal("nonpositive delay")
				}
				want := 1
				if mode == "present" {
					want = 0
				}
				if waits == 2 {
					want++
				}
				if calls != want {
					t.Fatalf("wait %d calls=%d want=%d", waits, calls, want)
				}
				if waits == 2 {
					cancel()
					return false
				}
				return true
			})
			if waits != 2 {
				t.Fatalf("scheduler stopped after failure: %d", waits)
			}
		})
	}
	r := runner(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { r.Schedule(ctx, nil); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not stop scheduler")
	}
}
