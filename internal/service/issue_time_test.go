package service_test

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func TestIssueTimeNonFinite(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "time.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	s := service.New(db, nil)
	if _, err := s.CreateWorkspace(ctx, "test", "work", "Work"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, "test", "work", "AA", "Project", nil); err != nil {
		t.Fatal(err)
	}
	i, _, err := s.CreateIssue(ctx, "test", "work", service.CreateIssueInput{ProjectKey: "AA", Title: "time"})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, actual := range []bool{false, true} {
			create := service.CreateIssueInput{ProjectKey: "AA", Title: "bad", EstimateHours: &v}
			update := service.UpdateIssueInput{Version: i.Version, EstimateHoursSet: true, EstimateHours: &v}
			if actual {
				create.EstimateHours = nil
				create.ActualHours = &v
				update.EstimateHoursSet = false
				update.ActualHoursSet = true
				update.ActualHours = &v
			}
			if _, _, err := s.CreateIssue(ctx, "test", "work", create); !errors.Is(err, service.ErrInvalidArgument) {
				t.Fatalf("create %v: %v", v, err)
			}
			if _, err := s.UpdateIssue(ctx, "test", "work", i.Identifier(), update); !errors.Is(err, service.ErrInvalidArgument) {
				t.Fatalf("update %v: %v", v, err)
			}
		}
	}
}
