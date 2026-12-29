package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidCursor = errors.New("invalid cursor")

type ListIssuesInput struct {
	ProjectKey, Status, Label, Query string
	Priority                         *int
	IncludeArchived                  bool
	Limit                            int
	Cursor                           *string
}
type issueCursor struct {
	Version   int    `json:"v"`
	Workspace int64  `json:"w"`
	Filter    string `json:"f"`
	Priority  *int   `json:"p"`
	ID        int64  `json:"id"`
}

func searchTerms(query string) ([]string, error) {
	if !utf8.ValidString(query) || utf8.RuneCountInString(query) > 200 {
		return nil, ErrInvalidArgument
	}
	return strings.Fields(query), nil
}

func searchFilterDigest(terms []string, filterValues ...any) string {
	// 空白查詢保留既有摘要，讓舊游標繼續有效。
	if len(terms) > 0 {
		filterValues = append(filterValues, terms)
	}
	filters, _ := json.Marshal(filterValues)
	return fmt.Sprintf("%x", sha256.Sum256(filters))
}

func needsLike(term string) bool {
	hasLetterOrDigit := false
	for _, r := range term {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasLetterOrDigit = true
		}
	}
	return !hasLetterOrDigit
}

func searchClause(terms []string, alias, bodyColumn, ftsTable string) (string, []any) {
	useLike := false
	for _, term := range terms {
		if needsLike(term) {
			useLike = true
			break
		}
	}
	if useLike {
		escape := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
		var clause string
		var args []any
		for _, term := range terms {
			clause += fmt.Sprintf(` AND (%s.title LIKE ? ESCAPE '\' OR %s.%s LIKE ? ESCAPE '\')`, alias, alias, bodyColumn)
			pattern := "%" + escape.Replace(term) + "%"
			args = append(args, pattern, pattern)
		}
		return clause, args
	}
	quoted := make([]string, len(terms))
	for n, term := range terms {
		quoted[n] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	}
	return fmt.Sprintf(" AND %s.id IN (SELECT rowid FROM %s WHERE %s MATCH ?)", alias, ftsTable, ftsTable), []any{strings.Join(quoted, " ")}
}

func (s *Service) ListIssues(ctx context.Context, workspace string, in ListIssuesInput) ([]Issue, *string, error) {
	if guest(ctx) {
		in.IncludeArchived = false
	}
	terms, err := searchTerms(in.Query)
	if err != nil {
		return nil, nil, err
	}
	in.ProjectKey = strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Limit < 1 || in.Limit > 100 || in.Status != "" && !ValidIssueStatus(in.Status) || in.Priority != nil && (*in.Priority < 0 || *in.Priority > 4) {
		return nil, nil, ErrInvalidArgument
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, nil, err
	}
	digest := searchFilterDigest(terms, in.ProjectKey, in.Status, in.Priority, in.Label, in.IncludeArchived)
	if guest(ctx) {
		digest = searchFilterDigest(terms, in.ProjectKey, in.Status, in.Priority, in.Label, in.IncludeArchived, "guest")
	}
	var c issueCursor
	if in.Cursor != nil {
		data, err := base64.RawURLEncoding.DecodeString(*in.Cursor)
		if err != nil || json.Unmarshal(data, &c) != nil || c.Version != 1 || c.Workspace != wid || c.Filter != digest || c.Priority == nil || *c.Priority < 0 || *c.Priority > 4 || c.ID < 1 {
			return nil, nil, ErrInvalidCursor
		}
	}
	c.Version = 1
	c.Workspace = wid
	c.Filter = digest
	where := " WHERE p.workspace_id=?" + guestIssue(ctx, "i", "p")
	args := []any{wid}
	if in.ProjectKey != "" {
		id, err := projectIDByKey(ctx, s.db, wid, in.ProjectKey)
		if err != nil {
			return nil, nil, err
		}
		where += " AND i.project_id=?"
		args = append(args, id)
	}
	if in.Status != "" {
		where += " AND i.status=?"
		args = append(args, in.Status)
	}
	if in.Priority != nil {
		where += " AND i.priority=?"
		args = append(args, *in.Priority)
	}
	if in.Label != "" {
		var id int64
		err = s.db.QueryRowContext(ctx, "SELECT id FROM labels l WHERE workspace_id=? AND name=?"+guestLabel(ctx, "l"), wid, in.Label).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, unavailable(ctx)
		}
		if err != nil {
			return nil, nil, err
		}
		where += " AND EXISTS (SELECT 1 FROM issue_labels il WHERE il.issue_id=i.id AND il.label_id=?)"
		args = append(args, id)
	}
	if !guest(ctx) && !in.IncludeArchived {
		where += " AND i.archived_at IS NULL"
	}
	if len(terms) > 0 {
		clause, searchArgs := searchClause(terms, "i", "description", "issues_fts")
		where += clause
		args = append(args, searchArgs...)
	}
	if in.Cursor != nil {
		where += " AND (i.priority,i.id) > (?,?)"
		args = append(args, *c.Priority, c.ID)
	}
	args = append(args, in.Limit+1)
	rows, err := s.db.QueryContext(ctx, issueListSelect(ctx)+where+" ORDER BY i.priority ASC,i.id ASC LIMIT ?", args...)
	if err != nil {
		return nil, nil, err
	}
	issues := make([]Issue, 0)
	for rows.Next() {
		i, err := scanIssue(rows)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		issues = append(issues, i)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if closeErr != nil {
		return nil, nil, closeErr
	}
	var next *string
	if len(issues) > in.Limit {
		issues = issues[:in.Limit]
		last := issues[len(issues)-1]
		c.Priority = &last.Priority
		c.ID = last.ID
		data, _ := json.Marshal(c)
		encoded := base64.RawURLEncoding.EncodeToString(data)
		next = &encoded
	}
	if len(issues) == 0 {
		return issues, next, nil
	}
	labelArgs := make([]any, len(issues))
	byID := make(map[int64]*Issue, len(issues))
	for n := range issues {
		issues[n].Labels = make([]Label, 0)
		labelArgs[n] = issues[n].ID
		byID[issues[n].ID] = &issues[n]
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(issues)), ",")
	rows, err = s.db.QueryContext(ctx, `SELECT il.issue_id,l.id,l.workspace_id,l.name,l.color FROM issue_labels il JOIN labels l ON l.id=il.label_id JOIN issues i ON i.id=il.issue_id JOIN projects p ON p.id=i.project_id WHERE il.issue_id IN (`+placeholders+`)`+guestIssue(ctx, "i", "p")+` ORDER BY il.issue_id,l.name`, labelArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var label Label
		if err := rows.Scan(&id, &label.ID, &label.WorkspaceID, &label.Name, &label.Color); err != nil {
			return nil, nil, err
		}
		i := byID[id]
		i.Labels = append(i.Labels, label)
	}
	return issues, next, rows.Err()
}
