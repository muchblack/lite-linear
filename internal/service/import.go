package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type importData struct {
	created  string
	archived *string
	comments []string
}

// ImportIssue is CLI-only: metadata and comments commit together with the normal create path.
func (s *Service) ImportIssue(ctx context.Context, workspace string, in CreateIssueInput, created string, archived *string, comments []string) (Issue, bool, error) {
	if in.RequestID == nil || !strings.HasPrefix(*in.RequestID, "linear:") {
		return Issue{}, false, ErrInvalidArgument
	}
	return s.createIssue(ctx, "cli", workspace, in, nil, &importData{created, archived, comments})
}

func writeImport(ctx context.Context, conn *sql.Conn, id int64, in *importData) error {
	const layout = "2006-01-02 15:04:05"
	if _, err := time.Parse(layout, in.created); err != nil {
		return ErrInvalidArgument
	}
	if in.archived != nil {
		if _, err := time.Parse(layout, *in.archived); err != nil {
			return ErrInvalidArgument
		}
	}
	if _, err := conn.ExecContext(ctx, "UPDATE issues SET created_at=?,archived_at=? WHERE id=?", in.created, in.archived, id); err != nil {
		return err
	}
	for _, body := range in.comments {
		if !utf8.ValidString(body) || strings.TrimSpace(body) == "" || len(body) > 20000 {
			return ErrInvalidArgument
		}
		var commentID int64
		if err := conn.QueryRowContext(ctx, "INSERT INTO comments(issue_id,author,body) VALUES (?,'cli',?) RETURNING id", id, body).Scan(&commentID); err != nil {
			return err
		}
		value, _ := json.Marshal(strconv.FormatInt(commentID, 10))
		if _, err := conn.ExecContext(ctx, "INSERT INTO activity(issue_id,actor,field,new_value) VALUES (?,'cli','comment_added',?)", id, string(value)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ImportedIssue(ctx context.Context, workspace, requestID string) (Issue, error) {
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return Issue{}, err
	}
	return scanIssue(s.db.QueryRowContext(ctx, issueSelect+" WHERE p.workspace_id=? AND i.request_id=?", wid, requestID))
}
