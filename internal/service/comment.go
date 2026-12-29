package service

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/store"
)

type Comment struct {
	ID, IssueID             int64
	Author, Body, CreatedAt string
}

type Activity struct {
	ID, IssueID             int64
	Actor, Field, CreatedAt string
	OldValue, NewValue      json.RawMessage
}

type historyCursor struct {
	Version   int    `json:"v"`
	Kind      string `json:"kind"`
	Workspace int64  `json:"w"`
	Issue     int64  `json:"issue"`
	ID        int64  `json:"id"`
}

func historyStart(kind string, wid, id int64, cursor *string) (historyCursor, error) {
	c := historyCursor{Version: 1, Kind: kind, Workspace: wid, Issue: id}
	if cursor != nil {
		c = historyCursor{}
		b, err := base64.RawURLEncoding.DecodeString(*cursor)
		if err != nil || json.Unmarshal(b, &c) != nil || c.Version != 1 || c.Kind != kind || c.Workspace != wid || c.Issue != id || c.ID < 1 {
			return c, ErrInvalidCursor
		}
	}
	return c, nil
}

func historyNext(c historyCursor, id int64) *string {
	c.ID = id
	b, _ := json.Marshal(c)
	v := base64.RawURLEncoding.EncodeToString(b)
	return &v
}

func historyPage[T any](ctx context.Context, q issueQuery, kind string, wid, id int64, limit int, cursor *string, descending bool, query string, scan func(*sql.Rows) (T, int64, error)) ([]T, *string, error) {
	c, err := historyStart(kind, wid, id, cursor)
	if err != nil {
		return nil, nil, err
	}
	if descending && cursor == nil {
		c.ID = math.MaxInt64
	}
	rows, err := q.QueryContext(ctx, query, id, c.ID, limit+1)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	data := make([]T, 0)
	var lastID int64
	for rows.Next() {
		v, rowID, err := scan(rows)
		if err != nil {
			return nil, nil, err
		}
		data = append(data, v)
		if len(data) == limit {
			lastID = rowID
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *string
	if len(data) > limit {
		data = data[:limit]
		next = historyNext(c, lastID)
	}
	return data, next, nil
}

func readComments(ctx context.Context, q issueQuery, wid, id int64, limit int, cursor *string) ([]Comment, *string, error) {
	return historyPage(ctx, q, "comments", wid, id, limit, cursor, false,
		`SELECT c.id,c.issue_id,c.author,c.body,c.created_at FROM comments c JOIN issues i ON i.id=c.issue_id JOIN projects p ON p.id=i.project_id WHERE c.issue_id=? AND c.id>?`+guestIssue(ctx, "i", "p")+` ORDER BY c.id LIMIT ?`,
		func(rows *sql.Rows) (Comment, int64, error) {
			var c Comment
			err := rows.Scan(&c.ID, &c.IssueID, &c.Author, &c.Body, &c.CreatedAt)
			return c, c.ID, err
		})
}

func (s *Service) ListComments(ctx context.Context, workspace, ref string, limit int, cursor *string) ([]Comment, *string, error) {
	if limit < 1 || limit > 100 {
		return nil, nil, ErrInvalidArgument
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, nil, err
	}
	i, err := resolveIssue(ctx, s.db, wid, ref)
	if err != nil {
		return nil, nil, err
	}
	return readComments(ctx, s.db, wid, i.ID, limit, cursor)
}

func (s *Service) ListActivity(ctx context.Context, workspace, ref string, limit int, cursor *string) ([]Activity, *string, error) {
	if limit < 1 || limit > 100 {
		return nil, nil, ErrInvalidArgument
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, nil, err
	}
	i, err := resolveIssue(ctx, s.db, wid, ref)
	if err != nil {
		return nil, nil, err
	}
	return historyPage(ctx, s.db, "activity", wid, i.ID, limit, cursor, false,
		`SELECT id,issue_id,actor,field,old_value,new_value,created_at FROM activity WHERE issue_id=? AND id>? ORDER BY id LIMIT ?`,
		func(rows *sql.Rows) (Activity, int64, error) {
			var a Activity
			var oldValue, newValue sql.NullString
			err := rows.Scan(&a.ID, &a.IssueID, &a.Actor, &a.Field, &oldValue, &newValue, &a.CreatedAt)
			if oldValue.Valid {
				a.OldValue = json.RawMessage(oldValue.String)
			}
			if newValue.Valid {
				a.NewValue = json.RawMessage(newValue.String)
			}
			return a, a.ID, err
		})
}

func (s *Service) CreateComment(ctx context.Context, actor, workspace, ref, body string) (Comment, error) {
	body = strings.TrimSpace(body)
	if !utf8.ValidString(body) || len(body) < 1 || len(body) > 20000 {
		return Comment{}, ErrInvalidArgument
	}
	var c Comment
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		i, err := resolveIssue(ctx, conn, wid, ref)
		if err != nil {
			return err
		}
		err = conn.QueryRowContext(ctx, `INSERT INTO comments(issue_id,author,body) VALUES (?,?,?) RETURNING id,issue_id,author,body,created_at`, i.ID, actor, body).Scan(&c.ID, &c.IssueID, &c.Author, &c.Body, &c.CreatedAt)
		if err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, `UPDATE issues SET updated_at=datetime('now') WHERE id=?`, i.ID); err != nil {
			return err
		}
		value, _ := json.Marshal(strconv.FormatInt(c.ID, 10))
		_, err = conn.ExecContext(ctx, `INSERT INTO activity(issue_id,actor,field,new_value) VALUES (?,?,'comment_added',?)`, i.ID, actor, string(value))
		return err
	})
	return c, err
}
