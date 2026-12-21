package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/store"
)

type Document struct {
	ID, WorkspaceID, ProjectID, Version                         int64
	WorkspaceKey, ProjectKey, Title, Body, CreatedAt, UpdatedAt string
	ArchivedAt                                                  *string
}

type ListDocumentsInput struct {
	ProjectKey, Query string
	IncludeArchived   bool
	Limit             int
	Cursor            *string
}

type documentCursor struct {
	Version   int    `json:"v"`
	Workspace int64  `json:"w"`
	Filter    string `json:"f"`
	UpdatedAt string `json:"t"`
	ID        int64  `json:"id"`
}

func (s *Service) ListDocuments(ctx context.Context, workspace string, in ListDocumentsInput) ([]Document, *string, error) {
	terms, err := searchTerms(in.Query)
	if err != nil {
		return nil, nil, err
	}
	in.ProjectKey = strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 100 {
		return nil, nil, ErrInvalidArgument
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, nil, err
	}
	digest := searchFilterDigest(terms, in.ProjectKey, in.IncludeArchived)
	var c documentCursor
	if in.Cursor != nil {
		raw, err := base64.RawURLEncoding.DecodeString(*in.Cursor)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Version != 1 || c.Workspace != wid || c.Filter != digest || c.ID < 1 {
			return nil, nil, ErrInvalidCursor
		}
		if _, err := time.Parse("2006-01-02 15:04:05", c.UpdatedAt); err != nil {
			return nil, nil, ErrInvalidCursor
		}
	}
	c.Version, c.Workspace, c.Filter = 1, wid, digest
	where := ` WHERE p.workspace_id=?`
	args := []any{wid}
	if in.ProjectKey != "" {
		pid, err := projectIDByKey(ctx, s.db, wid, in.ProjectKey)
		if err != nil {
			return nil, nil, err
		}
		where += ` AND d.project_id=?`
		args = append(args, pid)
	}
	if !in.IncludeArchived {
		where += ` AND d.archived_at IS NULL`
	}
	if len(terms) > 0 {
		clause, searchArgs := searchClause(terms, "d", "body", "documents_fts")
		where += clause
		args = append(args, searchArgs...)
	}
	if in.Cursor != nil {
		where += ` AND (d.updated_at,d.id)<(?,?)`
		args = append(args, c.UpdatedAt, c.ID)
	}
	args = append(args, in.Limit+1)
	// 清單不讀取內文，避免大文件佔用分頁記憶體。
	rows, err := s.db.QueryContext(ctx, documentListSelect+where+` ORDER BY d.updated_at DESC,d.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	documents := make([]Document, 0)
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, nil, err
		}
		documents = append(documents, d)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *string
	if len(documents) > in.Limit {
		documents = documents[:in.Limit]
		last := documents[len(documents)-1]
		c.UpdatedAt, c.ID = last.UpdatedAt, last.ID
		raw, _ := json.Marshal(c)
		encoded := base64.RawURLEncoding.EncodeToString(raw)
		next = &encoded
	}
	return documents, next, nil
}

type CreateDocumentInput struct {
	ProjectKey string  `json:"project_key"`
	Title      string  `json:"title"`
	Body       string  `json:"body"`
	RequestID  *string `json:"request_id"`
}

type UpdateDocumentInput struct {
	Version  int64
	Title    *string
	Body     *string
	Archived *bool
}

func (s *Service) UpdateDocument(ctx context.Context, actor, workspace, ref string, in UpdateDocumentInput) (Document, error) {
	if in.Version < 1 {
		return Document{}, ErrInvalidArgument
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if !validName(title, 200) {
			return Document{}, ErrInvalidArgument
		}
		in.Title = &title
	}
	if in.Body != nil && (!utf8.ValidString(*in.Body) || len(*in.Body) > 100000) {
		return Document{}, ErrInvalidArgument
	}
	id, err := decimalID(ref)
	if err != nil {
		return Document{}, ErrNotFound
	}
	var result Document
	err = store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		current, err := scanDocument(conn.QueryRowContext(ctx, documentSelect+` WHERE p.workspace_id=? AND d.id=?`, wid, id))
		if err != nil {
			return err
		}
		if in.Version != current.Version {
			return &ErrVersionConflict{CurrentVersion: current.Version}
		}
		title, body, archived := current.Title, current.Body, current.ArchivedAt != nil
		if in.Title != nil {
			title = *in.Title
		}
		if in.Body != nil {
			body = *in.Body
		}
		if in.Archived != nil {
			archived = *in.Archived
		}
		if title == current.Title && body == current.Body && archived == (current.ArchivedAt != nil) {
			result = current
			return nil
		}
		_, err = conn.ExecContext(ctx, `UPDATE documents SET title=?,body=?,archived_at=CASE WHEN ? THEN COALESCE(archived_at,datetime('now')) ELSE NULL END,version=version+1,updated_at=datetime('now') WHERE id=? AND project_id IN (SELECT id FROM projects WHERE workspace_id=?)`, title, body, archived, id, wid)
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO document_revisions(document_id,version,title,body,actor) VALUES (?,?,?,?,?)`, id, current.Version, current.Title, current.Body, actor)
		if err != nil {
			return err
		}
		result, err = scanDocument(conn.QueryRowContext(ctx, documentSelect+` WHERE p.workspace_id=? AND d.id=?`, wid, id))
		return err
	})
	return result, err
}

const documentSelect = `SELECT d.id,p.workspace_id,w.key,d.project_id,p.key,d.title,d.body,d.version,d.archived_at,d.created_at,d.updated_at FROM documents d JOIN projects p ON p.id=d.project_id JOIN workspaces w ON w.id=p.workspace_id`
const documentListSelect = `SELECT d.id,p.workspace_id,w.key,d.project_id,p.key,d.title,'',d.version,d.archived_at,d.created_at,d.updated_at FROM documents d JOIN projects p ON p.id=d.project_id JOIN workspaces w ON w.id=p.workspace_id`

func scanDocument(row interface{ Scan(...any) error }) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.WorkspaceID, &d.WorkspaceKey, &d.ProjectID, &d.ProjectKey, &d.Title, &d.Body, &d.Version, &d.ArchivedAt, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

func (s *Service) GetDocument(ctx context.Context, workspace, ref string) (Document, error) {
	id, err := decimalID(ref)
	if err != nil {
		return Document{}, ErrNotFound
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return Document{}, err
	}
	return scanDocument(s.db.QueryRowContext(ctx, documentSelect+` WHERE p.workspace_id=? AND d.id=?`, wid, id))
}

type DocumentRevision struct {
	DocumentID, Version           int64
	Title, Body, Actor, CreatedAt string
}

func (s *Service) ListDocumentRevisions(ctx context.Context, workspace, ref string, limit int, cursor *string) ([]DocumentRevision, *string, error) {
	if limit < 1 || limit > 100 {
		return nil, nil, ErrInvalidArgument
	}
	d, err := s.GetDocument(ctx, workspace, ref)
	if err != nil {
		return nil, nil, err
	}
	return historyPage(ctx, s.db, "document_revisions", d.WorkspaceID, d.ID, limit, cursor, true,
		`SELECT r.id,r.version,r.title,r.actor,r.created_at FROM document_revisions r WHERE r.document_id=? AND r.id<? ORDER BY r.id DESC LIMIT ?`,
		func(rows *sql.Rows) (DocumentRevision, int64, error) {
			var r DocumentRevision
			var id int64
			err := rows.Scan(&id, &r.Version, &r.Title, &r.Actor, &r.CreatedAt)
			return r, id, err
		})
}

func (s *Service) GetDocumentRevision(ctx context.Context, workspace, ref, version string) (DocumentRevision, error) {
	d, err := s.GetDocument(ctx, workspace, ref)
	if err != nil {
		return DocumentRevision{}, err
	}
	v, err := decimalID(version)
	if err != nil {
		return DocumentRevision{}, ErrNotFound
	}
	var r DocumentRevision
	err = s.db.QueryRowContext(ctx, `SELECT r.document_id,r.version,r.title,r.body,r.actor,r.created_at FROM document_revisions r WHERE r.document_id=? AND r.version=?`, d.ID, v).Scan(&r.DocumentID, &r.Version, &r.Title, &r.Body, &r.Actor, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

func (s *Service) CreateDocument(ctx context.Context, actor, workspace string, in CreateDocumentInput) (Document, bool, error) {
	in.ProjectKey = strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	in.Title = strings.TrimSpace(in.Title)
	if !validName(in.Title, 200) || !utf8.ValidString(in.Body) || len(in.Body) > 100000 || !validRequestID(in.RequestID) {
		return Document{}, false, ErrInvalidArgument
	}
	var d Document
	replayed := false
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		var id int64
		pid, err := projectIDByKey(ctx, conn, wid, in.ProjectKey)
		if err != nil {
			return err
		}
		canonical, _ := json.Marshal([]any{wid, pid, in.Title, in.Body})
		hash := fmt.Sprintf("%x", sha256.Sum256(canonical))
		if in.RequestID != nil {
			var existingWorkspace int64
			var existingHash string
			err = conn.QueryRowContext(ctx, `SELECT d.id,p.workspace_id,d.request_hash FROM documents d JOIN projects p ON p.id=d.project_id WHERE d.request_id=?`, *in.RequestID).Scan(&id, &existingWorkspace, &existingHash)
			if err == nil {
				if existingWorkspace != wid || existingHash != hash {
					return ErrIdempotencyConflict
				}
				d, err = scanDocument(conn.QueryRowContext(ctx, documentSelect+` WHERE p.workspace_id=? AND d.id=?`, wid, id))
				replayed = true
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		err = conn.QueryRowContext(ctx, `INSERT INTO documents(project_id,title,body,request_id,request_hash) VALUES (?,?,?,?,?) RETURNING id`, pid, in.Title, in.Body, in.RequestID, hash).Scan(&id)
		if err != nil {
			return err
		}
		d, err = scanDocument(conn.QueryRowContext(ctx, documentSelect+` WHERE p.workspace_id=? AND d.id=?`, wid, id))
		return err
	})
	if err == nil && !replayed {
		s.logCreated(ctx, actor, "document", workspace, strconv.FormatInt(d.ID, 10), d.Title)
	}
	return d, replayed, err
}
