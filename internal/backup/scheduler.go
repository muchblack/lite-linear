package backup

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

func NextRun(now time.Time) time.Time {
	now = now.UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}
func (r *Runner) Schedule(ctx context.Context, wait func(context.Context, time.Duration) bool) {
	now := r.Now
	if now == nil {
		now = time.Now
	}
	if wait == nil {
		wait = func(ctx context.Context, d time.Duration) bool {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-timer.C:
				return true
			}
		}
	}
	run := func() { job, cancel := context.WithTimeout(ctx, 30*time.Minute); defer cancel(); r.Run(job) }
	if ctx.Err() != nil {
		return
	}
	today := now().UTC().Format("2006-01-02")
	present := false
	entries, _ := os.ReadDir(r.Dir)
	for _, e := range entries {
		date, ok := finalDate(e.Name())
		if !ok || date.Format("2006-01-02") != today {
			continue
		}
		info, err := os.Lstat(filepath.Join(r.Dir, e.Name()))
		if err == nil && info.Mode().IsRegular() {
			present = true
			break
		}
	}
	if !present {
		run()
	}
	for ctx.Err() == nil {
		current := now()
		if !wait(ctx, NextRun(current).Sub(current)) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		run()
	}
}
