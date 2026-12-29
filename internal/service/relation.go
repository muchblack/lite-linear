package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/muchblack/lite-linear/internal/store"
)

type IssueSummary struct {
	ID, Seq                   int64
	ProjectKey, Title, Status string
	ArchivedAt                *string
}

func (i IssueSummary) Identifier() string { return i.ProjectKey + "-" + strconv.FormatInt(i.Seq, 10) }

func issueRelations(ctx context.Context, q issueQuery, i *Issue) error {
	for _, group := range []struct {
		target *[]IssueSummary
		where  string
		args   []any
	}{
		{&i.Children, `i.parent_id=?`, []any{i.ID}},
		{&i.Blocks, `i.id IN (SELECT related_issue_id FROM issue_relations WHERE issue_id=? AND type='blocks')`, []any{i.ID}},
		{&i.BlockedBy, `i.id IN (SELECT issue_id FROM issue_relations WHERE related_issue_id=? AND type='blocks')`, []any{i.ID}},
		{&i.Relates, `i.id IN (SELECT related_issue_id FROM issue_relations WHERE issue_id=? AND type='relates' UNION SELECT issue_id FROM issue_relations WHERE related_issue_id=? AND type='relates')`, []any{i.ID, i.ID}},
	} {
		if err := readSummaries(ctx, q, group.target, group.where, append([]any{i.WorkspaceID}, group.args...)...); err != nil {
			return err
		}
	}
	return nil
}

func readSummaries(ctx context.Context, q issueQuery, target *[]IssueSummary, where string, args ...any) error {
	rows, err := q.QueryContext(ctx, `SELECT i.id,p.key,i.seq,i.title,i.status,i.archived_at FROM issues i JOIN projects p ON p.id=i.project_id WHERE p.workspace_id=? AND `+where+guestIssue(ctx, "i", "p")+` ORDER BY i.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	*target = make([]IssueSummary, 0)
	for rows.Next() {
		var summary IssueSummary
		if err = rows.Scan(&summary.ID, &summary.ProjectKey, &summary.Seq, &summary.Title, &summary.Status, &summary.ArchivedAt); err != nil {
			return err
		}
		*target = append(*target, summary)
	}
	return rows.Err()
}

type RelationInput struct {
	IssueRef   string `json:"issue_id"`
	RelatedRef string `json:"related_issue_id"`
	Type       string `json:"type"`
}

func (s *Service) AddRelation(ctx context.Context, actor, workspace string, in RelationInput) (bool, error) {
	return s.changeRelation(ctx, actor, workspace, in, true)
}
func (s *Service) RemoveRelation(ctx context.Context, actor, workspace string, in RelationInput) (bool, error) {
	return s.changeRelation(ctx, actor, workspace, in, false)
}
func (s *Service) changeRelation(ctx context.Context, actor, workspace string, in RelationInput, add bool) (bool, error) {
	if in.Type != "blocks" && in.Type != "relates" {
		return false, ErrInvalidArgument
	}
	changed := false
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		a, err := resolveIssue(ctx, conn, wid, in.IssueRef)
		if err != nil {
			return err
		}
		b, err := resolveIssue(ctx, conn, wid, in.RelatedRef)
		if err != nil {
			return err
		}
		if a.ID == b.ID {
			return ErrInvalidArgument
		}
		if in.Type == "relates" && a.ID > b.ID {
			a, b = b, a
		}
		var exists bool
		if err = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM issue_relations WHERE issue_id=? AND related_issue_id=? AND type=?)`, a.ID, b.ID, in.Type).Scan(&exists); err != nil {
			return err
		}
		if exists == add {
			return nil
		}
		if add && in.Type == "blocks" {
			var cycle bool
			err = conn.QueryRowContext(ctx, `WITH RECURSIVE reachable(id) AS (
    SELECT ? UNION SELECT r.related_issue_id FROM issue_relations r JOIN reachable p ON r.issue_id=p.id WHERE r.type='blocks'
   ) SELECT EXISTS(SELECT 1 FROM reachable WHERE id=?)`, b.ID, a.ID).Scan(&cycle)
			if err != nil {
				return err
			}
			if cycle {
				return ErrCycleDetected
			}
		}
		query := `DELETE FROM issue_relations WHERE issue_id=? AND related_issue_id=? AND type=?`
		field := "relation_removed"
		if add {
			query = `INSERT INTO issue_relations(issue_id,related_issue_id,type) VALUES (?,?,?)`
			field = "relation_added"
		}
		if _, err = conn.ExecContext(ctx, query, a.ID, b.ID, in.Type); err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, `UPDATE issues SET updated_at=datetime('now') WHERE id IN (?,?)`, a.ID, b.ID); err != nil {
			return err
		}
		value, _ := json.Marshal(map[string]string{"type": in.Type, "from": strconv.FormatInt(a.ID, 10), "to": strconv.FormatInt(b.ID, 10)})
		for _, id := range []int64{a.ID, b.ID} {
			if _, err = conn.ExecContext(ctx, `INSERT INTO activity(issue_id,actor,field,new_value) VALUES (?,?,?,?)`, id, actor, field, string(value)); err != nil {
				return err
			}
		}
		changed = true
		return nil
	})
	return changed, err
}
