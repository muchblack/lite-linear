package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

func autoDatesIssue(t *testing.T, in CreateIssueInput) (*Service, Issue) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "dates.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	s := New(db, nil)
	s.now = func() time.Time { return time.Date(2030, 6, 15, 12, 0, 0, 0, time.Local) }
	if _, err := s.CreateWorkspace(ctx, "test", "work", "Work"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, "test", "work", "AA", "Project", nil); err != nil {
		t.Fatal(err)
	}
	in.ProjectKey, in.Title = "AA", "dates"
	i, _, err := s.CreateIssue(ctx, "test", "work", in)
	if err != nil {
		t.Fatal(err)
	}
	return s, i
}

func TestAutoDatesStarted(t *testing.T) {
	s, i := autoDatesIssue(t, CreateIssueInput{})
	ctx := context.Background()
	status := "in_progress"
	next, err := s.UpdateIssue(ctx, "operator", "work", i.Identifier(), UpdateIssueInput{Version: i.Version, Status: &status})
	if err != nil {
		t.Fatal(err)
	}
	if next.StartedOn == nil || *next.StartedOn != "2030-06-15" {
		t.Fatalf("started_on=%v, want pinned today", next.StartedOn)
	}
	if next.Version != i.Version+1 {
		t.Fatalf("version=%d", next.Version)
	}
	var actor, value string
	if err := s.db.QueryRow(`SELECT actor,new_value FROM activity WHERE issue_id=? AND field='started_on' AND old_value IS NULL`, i.ID).Scan(&actor, &value); err != nil {
		t.Fatal(err)
	}
	if actor != "operator" || value != `"`+*next.StartedOn+`"` {
		t.Fatalf("activity=%s %s", actor, value)
	}
}

func TestAutoDatesCompleted(t *testing.T) {
	started := "2030-06-01"
	s, i := autoDatesIssue(t, CreateIssueInput{Status: "in_progress", StartedOn: &started})
	status := "done"
	next, err := s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), UpdateIssueInput{Version: i.Version, Status: &status})
	if err != nil {
		t.Fatal(err)
	}
	if next.CompletedOn == nil || *next.CompletedOn != "2030-06-15" || next.StartedOn == nil || *next.StartedOn != started {
		t.Fatalf("dates=%v %v", next.StartedOn, next.CompletedOn)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM activity WHERE issue_id=? AND field='completed_on' AND actor='operator' AND old_value IS NULL AND new_value='"2030-06-15"'`, i.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 || next.Version != i.Version+1 {
		t.Fatalf("activity=%d version=%d", count, next.Version)
	}
}

func TestAutoDatesOrdering(t *testing.T) {
	past, future := "2030-06-01", "2030-07-01"
	for _, tc := range []struct {
		name, status string
		create       CreateIssueInput
		update       UpdateIssueInput
	}{
		{"reopen", "in_progress", CreateIssueInput{Status: "done", CompletedOn: &past}, UpdateIssueInput{}},
		{"complete", "done", CreateIssueInput{StartedOn: &future}, UpdateIssueInput{}},
		{"updated completion", "in_progress", CreateIssueInput{}, UpdateIssueInput{CompletedOnSet: true, CompletedOn: &past}},
		{"updated start", "done", CreateIssueInput{}, UpdateIssueInput{StartedOnSet: true, StartedOn: &future}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, i := autoDatesIssue(t, tc.create)
			in := tc.update
			in.Version, in.Status = i.Version, &tc.status
			next, err := s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), in)
			if err != nil {
				t.Fatalf("status-only auto-fill must not reject transition: %v", err)
			}
			if next.Status != tc.status || (tc.status == "in_progress" && next.StartedOn != nil) || (tc.status == "done" && next.CompletedOn != nil) {
				t.Fatalf("unexpected auto-fill: %+v", next)
			}
			var count int
			field := "started_on"
			if tc.status == "done" {
				field = "completed_on"
			}
			if err := s.db.QueryRow(`SELECT count(*) FROM activity WHERE issue_id=? AND field=?`, i.ID, field).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatalf("skipped auto-fill wrote activity: %d", count)
			}
		})
	}
	t.Run("explicit invalid still rejected", func(t *testing.T) {
		s, i := autoDatesIssue(t, CreateIssueInput{})
		status := "done"
		_, err := s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), UpdateIssueInput{Version: i.Version, Status: &status, StartedOnSet: true, StartedOn: &future, CompletedOnSet: true, CompletedOn: &past})
		if !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("invalid explicit dates: %v", err)
		}
	})
}

func TestAutoDatesExplicitAndExisting(t *testing.T) {
	date := "2030-06-10"
	for _, status := range []string{"in_progress", "done"} {
		for _, mode := range []string{"existing", "explicit", "null"} {
			t.Run(status+"/"+mode, func(t *testing.T) {
				create := CreateIssueInput{}
				in := UpdateIssueInput{Status: &status}
				field := "started_on"
				if status == "in_progress" {
					if mode == "existing" {
						create.StartedOn = &date
					} else {
						in.StartedOnSet = true
						if mode == "explicit" {
							in.StartedOn = &date
						}
					}
				} else {
					field = "completed_on"
					if mode == "existing" {
						create.CompletedOn = &date
					} else {
						in.CompletedOnSet = true
						if mode == "explicit" {
							in.CompletedOn = &date
						}
					}
				}
				s, i := autoDatesIssue(t, create)
				in.Version = i.Version
				next, err := s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), in)
				if err != nil {
					t.Fatal(err)
				}
				got, other := next.StartedOn, next.CompletedOn
				if status == "done" {
					got, other = next.CompletedOn, next.StartedOn
				}
				if other != nil || (mode == "null" && got != nil) || (mode != "null" && (got == nil || *got != date)) {
					t.Fatalf("dates=%v %v", got, other)
				}
				var count int
				if err := s.db.QueryRow(`SELECT count(*) FROM activity WHERE issue_id=? AND field=?`, i.ID, field).Scan(&count); err != nil {
					t.Fatal(err)
				}
				want := 0
				if mode == "explicit" {
					want = 1
				}
				if count != want {
					t.Fatalf("date activity=%d want %d", count, want)
				}
			})
		}
	}
}

func TestAutoDatesClearAndTransition(t *testing.T) {
	for _, status := range []string{"in_progress", "done"} {
		t.Run(status, func(t *testing.T) {
			s, i := autoDatesIssue(t, CreateIssueInput{})
			update := func(in UpdateIssueInput) {
				t.Helper()
				in.Version = i.Version
				var err error
				i, err = s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), in)
				if err != nil {
					t.Fatal(err)
				}
			}
			get := func() *string {
				if status == "in_progress" {
					return i.StartedOn
				}
				return i.CompletedOn
			}
			update(UpdateIssueInput{Status: &status})
			if get() == nil {
				t.Fatal("transition did not fill")
			}
			clear := UpdateIssueInput{StartedOnSet: status == "in_progress", CompletedOnSet: status == "done"}
			update(clear)
			title := "edited"
			update(UpdateIssueInput{Title: &title})
			update(UpdateIssueInput{Status: &status})
			if get() != nil {
				t.Fatal("non-transition refilled cleared date")
			}
			todo := "todo"
			update(UpdateIssueInput{Status: &todo})
			if get() != nil {
				t.Fatal("todo refilled date")
			}
			update(UpdateIssueInput{Status: &status})
			if get() == nil || *get() != "2030-06-15" {
				t.Fatal("next transition did not refill")
			}
			update(UpdateIssueInput{Status: &todo})
			if get() == nil || *get() != "2030-06-15" {
				t.Fatal("moving away cleared date")
			}
		})
	}
}

func TestAutoDatesCreate(t *testing.T) {
	for _, status := range []string{"in_progress", "done"} {
		t.Run(status, func(t *testing.T) {
			_, i := autoDatesIssue(t, CreateIssueInput{Status: status})
			if i.StartedOn != nil || i.CompletedOn != nil {
				t.Fatal("create filled dates")
			}
		})
	}
}

func TestAutoDatesPaused(t *testing.T) {
	started := "2030-06-01"
	s, i := autoDatesIssue(t, CreateIssueInput{Status: "in_progress", StartedOn: &started})
	for _, status := range []string{"paused", "in_progress"} {
		next, err := s.UpdateIssue(context.Background(), "operator", "work", i.Identifier(), UpdateIssueInput{Version: i.Version, Status: &status})
		if err != nil {
			t.Fatal(err)
		}
		if next.Status != status || next.StartedOn == nil || *next.StartedOn != started || next.CompletedOn != nil {
			t.Fatalf("dates changed: %+v", next)
		}
		i = next
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM activity WHERE issue_id=? AND field IN ('started_on','completed_on')`, i.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("unchanged dates wrote activity: %d", count)
	}
}
