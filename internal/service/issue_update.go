package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/store"
)

type UpdateIssueInput struct {
	TokensClaudeSet, TokensCodexSet, TokensAgySet                  bool
	TokensClaude, TokensCodex, TokensAgy                           *int64
	EstimateHoursSet, ActualHoursSet, StartedOnSet, CompletedOnSet bool
	EstimateHours, ActualHours                                     *float64
	StartedOn, CompletedOn                                         *string
	Version                                                        int64
	Title, Description, Status                                     *string
	Priority                                                       *int
	ParentSet                                                      bool
	ParentID                                                       *string
	LabelIDs                                                       *[]string
	Archived                                                       *bool
}
type ErrVersionConflict struct{ CurrentVersion int64 }

func (e *ErrVersionConflict) Error() string { return "version conflict" }

var ErrCycleDetected = errors.New("cycle detected")

func normalizeIssueUpdate(in UpdateIssueInput) (*int64, []int64, error) {
	if in.Version < 1 || in.Title != nil && !validName(strings.TrimSpace(*in.Title), 200) || in.Description != nil && (!utf8.ValidString(*in.Description) || len(*in.Description) > 100000) || in.Status != nil && !ValidIssueStatus(*in.Status) || in.Priority != nil && (*in.Priority < 0 || *in.Priority > 4) {
		return nil, nil, ErrInvalidArgument
	}
	var parent *int64
	if in.ParentSet && in.ParentID != nil {
		n, err := decimalID(*in.ParentID)
		if err != nil {
			return nil, nil, err
		}
		parent = &n
	}
	labels := make([]int64, 0)
	if in.LabelIDs != nil {
		for _, id := range *in.LabelIDs {
			n, err := decimalID(id)
			if err != nil {
				return nil, nil, err
			}
			labels = append(labels, n)
		}
		slices.Sort(labels)
		labels = slices.Compact(labels)
	}
	return parent, labels, nil
}

func checkIssueParent(ctx context.Context, conn *sql.Conn, current Issue, parent *int64) error {
	if parent == nil {
		return nil
	}
	var project int64
	var ancestor *int64
	err := conn.QueryRowContext(ctx, `SELECT i.project_id,i.parent_id FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.id=? AND p.workspace_id=?`, *parent, current.WorkspaceID).Scan(&project, &ancestor)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if project != current.ProjectID {
		return ErrInvalidArgument
	}
	seen := map[int64]bool{current.ID: true}
	id := *parent
	for {
		if seen[id] {
			return ErrCycleDetected
		}
		seen[id] = true
		if ancestor == nil {
			return nil
		}
		id = *ancestor
		err = conn.QueryRowContext(ctx, `SELECT parent_id FROM issues WHERE id=?`, id).Scan(&ancestor)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
}

type issueChange struct {
	field    string
	old, new any
}

func diffIssueUpdate(current Issue, in UpdateIssueInput, parent *int64, labels []int64) (next Issue, changes []issueChange, labelsChanged, archived bool) {
	next = current
	if in.TokensClaudeSet {
		next.TokensClaude = in.TokensClaude
	}
	if in.TokensCodexSet {
		next.TokensCodex = in.TokensCodex
	}
	if in.TokensAgySet {
		next.TokensAgy = in.TokensAgy
	}
	if in.EstimateHoursSet {
		next.EstimateHours = normalizeHours(in.EstimateHours)
	}
	if in.ActualHoursSet {
		next.ActualHours = normalizeHours(in.ActualHours)
	}
	if in.StartedOnSet {
		next.StartedOn = in.StartedOn
	}
	if in.CompletedOnSet {
		next.CompletedOn = in.CompletedOn
	}
	for _, c := range []issueChange{
		{"tokens_claude", nullableValue(current.TokensClaude), nullableValue(next.TokensClaude)},
		{"tokens_codex", nullableValue(current.TokensCodex), nullableValue(next.TokensCodex)},
		{"tokens_agy", nullableValue(current.TokensAgy), nullableValue(next.TokensAgy)},
		{"estimate_hours", nullableValue(current.EstimateHours), nullableValue(next.EstimateHours)},
		{"actual_hours", nullableValue(current.ActualHours), nullableValue(next.ActualHours)},
		{"started_on", nullableValue(current.StartedOn), nullableValue(next.StartedOn)},
		{"completed_on", nullableValue(current.CompletedOn), nullableValue(next.CompletedOn)},
	} {
		if c.old != c.new {
			changes = append(changes, c)
		}
	}
	if in.Title != nil {
		next.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		next.Description = *in.Description
	}
	if in.Status != nil {
		next.Status = *in.Status
	}
	if in.Priority != nil {
		next.Priority = *in.Priority
	}
	if in.ParentSet {
		next.ParentID = parent
	}
	if next.Title != current.Title {
		changes = append(changes, issueChange{"title", current.Title, next.Title})
	}
	if next.Description != current.Description {
		changes = append(changes, issueChange{"description", current.Description, next.Description})
	}
	if next.Status != current.Status {
		changes = append(changes, issueChange{"status", current.Status, next.Status})
	}
	if next.Priority != current.Priority {
		changes = append(changes, issueChange{"priority", current.Priority, next.Priority})
	}
	parentValue := func(id *int64) any {
		if id == nil {
			return nil
		}
		return strconv.FormatInt(*id, 10)
	}
	if parentValue(next.ParentID) != parentValue(current.ParentID) {
		changes = append(changes, issueChange{"parent_id", parentValue(current.ParentID), parentValue(next.ParentID)})
	}
	oldLabels := make([]int64, 0, len(current.Labels))
	for _, l := range current.Labels {
		oldLabels = append(oldLabels, l.ID)
	}
	slices.Sort(oldLabels)
	labelsChanged = in.LabelIDs != nil && !slices.Equal(labels, oldLabels)
	labelStrings := func(ids []int64) []string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, strconv.FormatInt(id, 10))
		}
		return out
	}
	if labelsChanged {
		changes = append(changes, issueChange{"labels", labelStrings(oldLabels), labelStrings(labels)})
	}
	archived = current.ArchivedAt != nil
	if in.Archived != nil && *in.Archived != archived {
		changes = append(changes, issueChange{"archived", archived, *in.Archived})
		archived = *in.Archived
	}
	return
}

func nullableValue[T comparable](v *T) any {
	if v == nil {
		return nil
	}
	return *v
}

func autoFillDates(in *UpdateIssueInput, current Issue, today string) {
	started, completed := current.StartedOn, current.CompletedOn
	if in.StartedOnSet {
		started = in.StartedOn
	}
	if in.CompletedOnSet {
		completed = in.CompletedOn
	}
	// 自動日期不能讓原本可成功的狀態更新違反日期順序。
	if *in.Status == "in_progress" && !in.StartedOnSet && current.StartedOn == nil && (completed == nil || today <= *completed) {
		in.StartedOnSet, in.StartedOn = true, &today
	}
	if *in.Status == "done" && !in.CompletedOnSet && current.CompletedOn == nil && (started == nil || *started <= today) {
		in.CompletedOnSet, in.CompletedOn = true, &today
	}
}

func (s *Service) UpdateIssue(ctx context.Context, actor, workspace, ref string, in UpdateIssueInput) (Issue, error) {
	parent, labels, err := normalizeIssueUpdate(in)
	if err != nil {
		return Issue{}, err
	}
	var result Issue
	err = store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		current, err := resolveIssue(ctx, conn, wid, ref)
		if err != nil {
			return err
		}
		if in.Version != current.Version {
			return &ErrVersionConflict{CurrentVersion: current.Version}
		}
		if err := issueLabels(ctx, conn, &current); err != nil {
			return err
		}
		for _, label := range labels {
			var id int64
			err := conn.QueryRowContext(ctx, `SELECT id FROM labels WHERE id=? AND workspace_id=?`, label, wid).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		if err := checkIssueParent(ctx, conn, current, parent); err != nil {
			return err
		}
		if in.Status != nil && *in.Status != current.Status {
			today := s.now().In(time.Local).Format("2006-01-02")
			autoFillDates(&in, current, today)
		}
		next, changes, labelsChanged, archived := diffIssueUpdate(current, in, parent, labels)
		if err := validateIssueTime(next.EstimateHours, next.ActualHours, next.StartedOn, next.CompletedOn); err != nil {
			return err
		}
		if err := validateIssueTokens(next.TokensClaude, next.TokensCodex, next.TokensAgy); err != nil {
			return err
		}
		if len(changes) == 0 {
			result = current
			result.Comments, result.CommentsNextCursor, err = readComments(ctx, conn, wid, current.ID, 50, nil)
			return err
		}
		if _, err = conn.ExecContext(ctx, `UPDATE issues SET title=?,description=?,status=?,priority=?,parent_id=?,estimate_hours=?,actual_hours=?,started_on=?,completed_on=?,tokens_claude=?,tokens_codex=?,tokens_agy=?,archived_at=CASE WHEN ? THEN COALESCE(archived_at,datetime('now')) ELSE NULL END,version=version+1,updated_at=datetime('now') WHERE id=?`, next.Title, next.Description, next.Status, next.Priority, next.ParentID, next.EstimateHours, next.ActualHours, next.StartedOn, next.CompletedOn, next.TokensClaude, next.TokensCodex, next.TokensAgy, archived, current.ID); err != nil {
			return err
		}
		if labelsChanged {
			if _, err = conn.ExecContext(ctx, `DELETE FROM issue_labels WHERE issue_id=?`, current.ID); err != nil {
				return err
			}
			for _, id := range labels {
				if _, err = conn.ExecContext(ctx, `INSERT INTO issue_labels(issue_id,label_id) VALUES (?,?)`, current.ID, id); err != nil {
					return err
				}
			}
		}
		for _, c := range changes {
			encode := func(value any) any {
				if value == nil {
					return nil
				}
				b, _ := json.Marshal(value)
				return string(b)
			}
			if _, err = conn.ExecContext(ctx, `INSERT INTO activity(issue_id,actor,field,old_value,new_value) VALUES (?,?,?,?,?)`, current.ID, actor, c.field, encode(c.old), encode(c.new)); err != nil {
				return err
			}
		}
		result, err = readIssue(ctx, conn, wid, current.ID)
		return err
	})
	return result, err
}
