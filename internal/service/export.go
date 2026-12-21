package service

import (
	"context"
	"database/sql"
	"errors"
)

type ExportSnapshot struct {
	SchemaVersion int64
	Workspace     Workspace
	Projects      []ExportProject
	Issues        []ExportIssue
	Comments      []Comment
	Activity      []ExportActivity
	Labels        []Label
	IssueLabels   []ExportIssueLabel
	Relations     []ExportRelation
	Documents     []ExportDocument
}

type ExportDocument struct {
	ID, ProjectID, Version                        int64
	ProjectKey, Title, Body, CreatedAt, UpdatedAt string
	RequestID, ArchivedAt                         *string
	Revisions                                     []ExportDocumentRevision
}

type ExportDocumentRevision struct {
	ID, DocumentID, Version       int64
	Title, Body, Actor, CreatedAt string
}

type ExportProject struct {
	ID, WorkspaceID, NextSeq int64
	Key, Name, CreatedAt     string
	NameZh                   *string
}

type ExportIssue struct {
	TokensClaude, TokensCodex, TokensAgy               *int64
	EstimateHours, ActualHours                         *float64
	StartedOn, CompletedOn                             *string
	ID, ProjectID, Seq, Version                        int64
	ProjectKey, Identifier, Title, Description, Status string
	Priority                                           int
	ParentID                                           *int64
	RequestID, ArchivedAt                              *string
	CreatedAt, UpdatedAt                               string
}

type ExportActivity struct {
	ID, IssueID             int64
	Actor, Field, CreatedAt string
	OldValue, NewValue      *string
}

type ExportIssueLabel struct{ IssueID, LabelID int64 }
type ExportRelation struct {
	IssueID, RelatedIssueID int64
	Type                    string
}

// ExportWorkspace assembles the snapshot before releasing its read transaction.
func (s *Service) ExportWorkspace(ctx context.Context, key string) (ExportSnapshot, error) {
	var snapshot ExportSnapshot
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ExportSnapshot{}, err
	}
	defer tx.Rollback()
	w := &snapshot.Workspace
	err = tx.QueryRowContext(ctx, "SELECT id,key,name,created_at FROM workspaces WHERE key=?", key).Scan(&w.ID, &w.Key, &w.Name, &w.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ExportSnapshot{}, ErrNotFound
	}
	if err != nil {
		return ExportSnapshot{}, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&snapshot.SchemaVersion); err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Projects, err = exportRows(ctx, tx, `SELECT id,workspace_id,key,name,next_seq,created_at,name_zh FROM projects WHERE workspace_id=? ORDER BY id`, w.ID, func(rows *sql.Rows) (ExportProject, error) {
		var p ExportProject
		err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Key, &p.Name, &p.NextSeq, &p.CreatedAt, &p.NameZh)
		return p, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Issues, err = exportRows(ctx, tx, `SELECT i.id,i.project_id,p.key AS project_key,i.seq,p.key || '-' || i.seq AS identifier,i.title,i.description,i.status,i.priority,i.parent_id,i.version,i.request_id,i.archived_at,i.created_at,i.updated_at,i.estimate_hours,i.actual_hours,i.started_on,i.completed_on,i.tokens_claude,i.tokens_codex,i.tokens_agy FROM issues i JOIN projects p ON p.id=i.project_id WHERE p.workspace_id=? ORDER BY i.id`, w.ID, func(rows *sql.Rows) (ExportIssue, error) {
		var i ExportIssue
		err := rows.Scan(&i.ID, &i.ProjectID, &i.ProjectKey, &i.Seq, &i.Identifier, &i.Title, &i.Description, &i.Status, &i.Priority, &i.ParentID, &i.Version, &i.RequestID, &i.ArchivedAt, &i.CreatedAt, &i.UpdatedAt, &i.EstimateHours, &i.ActualHours, &i.StartedOn, &i.CompletedOn, &i.TokensClaude, &i.TokensCodex, &i.TokensAgy)
		return i, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Comments, err = exportRows(ctx, tx, `SELECT c.id,c.issue_id,c.author,c.body,c.created_at FROM comments c JOIN issues i ON i.id=c.issue_id JOIN projects p ON p.id=i.project_id WHERE p.workspace_id=? ORDER BY c.id`, w.ID, func(rows *sql.Rows) (Comment, error) {
		var c Comment
		err := rows.Scan(&c.ID, &c.IssueID, &c.Author, &c.Body, &c.CreatedAt)
		return c, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Activity, err = exportRows(ctx, tx, `SELECT a.id,a.issue_id,a.actor,a.field,a.old_value,a.new_value,a.created_at FROM activity a JOIN issues i ON i.id=a.issue_id JOIN projects p ON p.id=i.project_id WHERE p.workspace_id=? ORDER BY a.id`, w.ID, func(rows *sql.Rows) (ExportActivity, error) {
		var a ExportActivity
		err := rows.Scan(&a.ID, &a.IssueID, &a.Actor, &a.Field, &a.OldValue, &a.NewValue, &a.CreatedAt)
		return a, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Labels, err = exportRows(ctx, tx, `SELECT id,workspace_id,name,color FROM labels WHERE workspace_id=? ORDER BY id`, w.ID, func(rows *sql.Rows) (Label, error) {
		var l Label
		err := rows.Scan(&l.ID, &l.WorkspaceID, &l.Name, &l.Color)
		return l, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.IssueLabels, err = exportRows(ctx, tx, `SELECT il.issue_id,il.label_id FROM issue_labels il JOIN issues i ON i.id=il.issue_id JOIN projects p ON p.id=i.project_id JOIN labels l ON l.id=il.label_id AND l.workspace_id=p.workspace_id WHERE p.workspace_id=? ORDER BY il.issue_id,il.label_id`, w.ID, func(rows *sql.Rows) (ExportIssueLabel, error) {
		var il ExportIssueLabel
		err := rows.Scan(&il.IssueID, &il.LabelID)
		return il, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Relations, err = exportRows(ctx, tx, `SELECT r.issue_id,r.related_issue_id,r.type FROM issue_relations r JOIN issues i ON i.id=r.issue_id JOIN projects p ON p.id=i.project_id JOIN issues other ON other.id=r.related_issue_id JOIN projects op ON op.id=other.project_id AND op.workspace_id=p.workspace_id WHERE p.workspace_id=? ORDER BY r.issue_id,r.related_issue_id,r.type`, w.ID, func(rows *sql.Rows) (ExportRelation, error) {
		var r ExportRelation
		err := rows.Scan(&r.IssueID, &r.RelatedIssueID, &r.Type)
		return r, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	snapshot.Documents, err = exportRows(ctx, tx, `SELECT d.id,d.project_id,p.key,d.title,d.body,d.version,d.request_id,d.archived_at,d.created_at,d.updated_at FROM documents d JOIN projects p ON p.id=d.project_id WHERE p.workspace_id=? ORDER BY d.id`, w.ID, func(rows *sql.Rows) (ExportDocument, error) {
		var d ExportDocument
		err := rows.Scan(&d.ID, &d.ProjectID, &d.ProjectKey, &d.Title, &d.Body, &d.Version, &d.RequestID, &d.ArchivedAt, &d.CreatedAt, &d.UpdatedAt)
		d.Revisions = make([]ExportDocumentRevision, 0)
		return d, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	revisions, err := exportRows(ctx, tx, `SELECT r.id,r.document_id,r.version,r.title,r.body,r.actor,r.created_at FROM document_revisions r JOIN documents d ON d.id=r.document_id JOIN projects p ON p.id=d.project_id WHERE p.workspace_id=? ORDER BY r.document_id,r.version,r.id`, w.ID, func(rows *sql.Rows) (ExportDocumentRevision, error) {
		var r ExportDocumentRevision
		err := rows.Scan(&r.ID, &r.DocumentID, &r.Version, &r.Title, &r.Body, &r.Actor, &r.CreatedAt)
		return r, err
	})
	if err != nil {
		return ExportSnapshot{}, err
	}
	documents := make(map[int64]*ExportDocument, len(snapshot.Documents))
	for n := range snapshot.Documents {
		d := &snapshot.Documents[n]
		documents[d.ID] = d
	}
	for _, r := range revisions {
		d := documents[r.DocumentID]
		d.Revisions = append(d.Revisions, r)
	}
	if err = tx.Commit(); err != nil {
		return ExportSnapshot{}, err
	}
	return snapshot, nil
}

func exportRows[T any](ctx context.Context, tx *sql.Tx, query string, workspaceID int64, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]T, 0)
	for rows.Next() {
		row, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
