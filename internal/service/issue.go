package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/store"
)

var ErrIdempotencyConflict = errors.New("idempotency conflict")

type Issue struct {
	TokensClaude, TokensCodex, TokensAgy                 *int64
	EstimateHours, ActualHours                           *float64
	StartedOn, CompletedOn                               *string
	ID, WorkspaceID, ProjectID, Seq, Version             int64
	WorkspaceKey, ProjectKey, Title, Description, Status string
	Priority                                             int
	ParentID                                             *int64
	ArchivedAt                                           *string
	CreatedAt, UpdatedAt                                 string
	Labels                                               []Label
	Comments                                             []Comment
	CommentsNextCursor                                   *string
	Children, Blocks, BlockedBy, Relates                 []IssueSummary
}

func (i Issue) Identifier() string { return i.ProjectKey + "-" + strconv.FormatInt(i.Seq, 10) }

type CreateIssueInput struct {
	TokensClaude  *int64   `json:"tokens_claude"`
	TokensCodex   *int64   `json:"tokens_codex"`
	TokensAgy     *int64   `json:"tokens_agy"`
	EstimateHours *float64 `json:"estimate_hours"`
	ActualHours   *float64 `json:"actual_hours"`
	StartedOn     *string  `json:"started_on"`
	CompletedOn   *string  `json:"completed_on"`
	ProjectKey    string   `json:"project_key"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Status        string   `json:"status"`
	Priority      int      `json:"priority"`
	ParentID      *string  `json:"parent_id"`
	LabelIDs      []string `json:"label_ids"`
	RequestID     *string  `json:"request_id"`
}
type issueQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func ValidIssueStatus(status string) bool {
	switch status {
	case "backlog", "todo", "in_progress", "paused", "done", "canceled":
		return true
	}
	return false
}
func decimalID(value string) (int64, error) {
	if value == "" || value[0] < '1' || value[0] > '9' {
		return 0, ErrInvalidArgument
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, ErrInvalidArgument
		}
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, ErrInvalidArgument
	}
	return id, nil
}

var issueSelect = issueSelectSQL("i.parent_id", "i.estimate_hours", "i.actual_hours", "i.tokens_claude", "i.tokens_codex", "i.tokens_agy")

// 欄位順序與 JOIN 只定義一次；訪客僅替換需要遮蔽的欄位運算式。
func issueSelectSQL(parent, estimateHours, actualHours, tokensClaude, tokensCodex, tokensAgy string) string {
	return fmt.Sprintf(`SELECT i.id,p.workspace_id,w.key,i.project_id,p.key,i.seq,i.title,i.description,i.status,i.priority,%s,i.version,i.archived_at,i.created_at,i.updated_at,%s,%s,i.started_on,i.completed_on,%s,%s,%s FROM issues i JOIN projects p ON p.id=i.project_id JOIN workspaces w ON w.id=p.workspace_id`, parent, estimateHours, actualHours, tokensClaude, tokensCodex, tokensAgy)
}

func scanIssue(row interface{ Scan(...any) error }) (Issue, error) {
	var i Issue
	err := row.Scan(&i.ID, &i.WorkspaceID, &i.WorkspaceKey, &i.ProjectID, &i.ProjectKey, &i.Seq, &i.Title, &i.Description, &i.Status, &i.Priority, &i.ParentID, &i.Version, &i.ArchivedAt, &i.CreatedAt, &i.UpdatedAt, &i.EstimateHours, &i.ActualHours, &i.StartedOn, &i.CompletedOn, &i.TokensClaude, &i.TokensCodex, &i.TokensAgy)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return i, err
}
func issueLabels(ctx context.Context, q issueQuery, i *Issue) error {
	// 每次讀標籤都重查票券可見性，避免只依賴先前的詳情查詢。
	rows, err := q.QueryContext(ctx, `SELECT l.id,l.workspace_id,l.name,l.color FROM labels l JOIN issue_labels il ON il.label_id=l.id JOIN issues i ON i.id=il.issue_id JOIN projects p ON p.id=i.project_id WHERE il.issue_id=?`+guestIssue(ctx, "i", "p")+` ORDER BY l.name`, i.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	i.Labels = make([]Label, 0)
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.WorkspaceID, &l.Name, &l.Color); err != nil {
			return err
		}
		i.Labels = append(i.Labels, l)
	}
	return rows.Err()
}
func readIssue(ctx context.Context, q issueQuery, workspace, id int64) (Issue, error) {
	i, err := scanIssue(q.QueryRowContext(ctx, issueSelect+" WHERE p.workspace_id=? AND i.id=?", workspace, id))
	if err == nil {
		err = issueDetails(ctx, q, &i)
	}
	return i, err
}
func (s *Service) GetIssue(ctx context.Context, workspace, ref string) (Issue, error) {
	return s.GetIssueWithComments(ctx, workspace, ref, 50, nil)
}

func (s *Service) GetIssueWithComments(ctx context.Context, workspace, ref string, limit int, cursor *string) (Issue, error) {
	if limit < 1 || limit > 100 {
		return Issue{}, ErrInvalidArgument
	}
	wid, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return Issue{}, err
	}
	i, err := resolveIssue(ctx, s.db, wid, ref)
	if err == nil {
		err = issueDetailsPage(ctx, s.db, &i, limit, cursor)
	}
	return i, err
}
func resolveIssue(ctx context.Context, q issueQuery, wid int64, ref string) (Issue, error) {
	// 訪客與登入者共用解析流程，但查詢本身就限制可見範圍。
	read := func(where string, args ...any) (Issue, error) {
		i, err := scanIssue(q.QueryRowContext(ctx, issueListSelect(ctx)+where+guestIssue(ctx, "i", "p"), args...))
		if errors.Is(err, ErrNotFound) {
			err = unavailable(ctx)
		}
		return i, err
	}
	if id, err := decimalID(ref); err == nil {
		return read(" WHERE p.workspace_id=? AND i.id=?", wid, id)
	}
	key, seq, ok := strings.Cut(strings.ToUpper(ref), "-")
	n, err := decimalID(seq)
	if !ok || !projectKey.MatchString(key) || err != nil {
		return Issue{}, unavailable(ctx)
	}
	pid, err := projectIDByKey(ctx, q, wid, key)
	if err != nil {
		return Issue{}, err
	}
	return read(" WHERE p.workspace_id=? AND i.project_id=? AND i.seq=?", wid, pid, n)
}
func issueDetails(ctx context.Context, q issueQuery, i *Issue) error {
	return issueDetailsPage(ctx, q, i, 50, nil)
}

func issueDetailsPage(ctx context.Context, q issueQuery, i *Issue, limit int, cursor *string) error {
	if err := issueLabels(ctx, q, i); err != nil {
		return err
	}
	var err error
	i.Comments, i.CommentsNextCursor, err = readComments(ctx, q, i.WorkspaceID, i.ID, limit, cursor)
	if err != nil {
		return err
	}
	return issueRelations(ctx, q, i)
}
func (s *Service) CreateIssue(ctx context.Context, actor, workspace string, in CreateIssueInput) (Issue, bool, error) {
	in, labels, err := normalizeCreateIssue(in)
	if err != nil {
		return Issue{}, false, err
	}
	return s.createIssue(ctx, actor, workspace, in, labels, nil)
}

func normalizeCreateIssue(in CreateIssueInput) (CreateIssueInput, []int64, error) {
	if err := validateIssueTokens(in.TokensClaude, in.TokensCodex, in.TokensAgy); err != nil {
		return in, nil, err
	}
	if err := validateIssueTime(in.EstimateHours, in.ActualHours, in.StartedOn, in.CompletedOn); err != nil {
		return in, nil, err
	}
	in.EstimateHours = normalizeHours(in.EstimateHours)
	in.ActualHours = normalizeHours(in.ActualHours)
	in.ProjectKey = strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	in.Title = strings.TrimSpace(in.Title)
	if in.Status == "" {
		in.Status = "todo"
	}
	if !validName(in.Title, 200) || !utf8.ValidString(in.Description) || len(in.Description) > 100000 || !ValidIssueStatus(in.Status) || in.Priority < 0 || in.Priority > 4 {
		return in, nil, ErrInvalidArgument
	}
	if in.ParentID != nil {
		if _, err := decimalID(*in.ParentID); err != nil {
			return in, nil, err
		}
	}
	labels := make([]int64, 0, len(in.LabelIDs))
	for _, id := range in.LabelIDs {
		n, err := decimalID(id)
		if err != nil {
			return in, nil, err
		}
		labels = append(labels, n)
	}
	slices.Sort(labels)
	labels = slices.Compact(labels)
	if !validRequestID(in.RequestID) {
		return in, nil, ErrInvalidArgument
	}
	return in, labels, nil
}

func normalizeHours(v *float64) *float64 {
	if v != nil && *v == 0 {
		zero := float64(0)
		return &zero
	}
	return v
}

func validateIssueTime(estimate, actual *float64, started, completed *string) error {
	for _, v := range []*float64{estimate, actual} {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > 10000 || math.Trunc(*v*4) != *v*4) {
			return ErrInvalidArgument
		}
	}
	for _, v := range []*string{started, completed} {
		if v == nil {
			continue
		}
		d, err := time.Parse("2006-01-02", *v)
		if err != nil || d.Format("2006-01-02") != *v {
			return ErrInvalidArgument
		}
	}
	if started != nil && completed != nil && *started > *completed {
		return ErrInvalidArgument
	}
	return nil
}

func validateIssueTokens(values ...*int64) error {
	for _, v := range values {
		if v != nil && (*v < 0 || *v > 9007199254740991) {
			return ErrInvalidArgument
		}
	}
	return nil
}

func validRequestID(id *string) bool {
	if id == nil {
		return true
	}
	if len(*id) < 1 || len(*id) > 128 {
		return false
	}
	for _, c := range *id {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func (s *Service) createIssue(ctx context.Context, actor, workspace string, in CreateIssueInput, labels []int64, imported *importData) (Issue, bool, error) {
	var i Issue
	replayed := false
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		wid, err := workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		if imported != nil {
			existing, lookupErr := scanIssue(conn.QueryRowContext(ctx, issueSelect+" WHERE i.request_id=?", *in.RequestID))
			if lookupErr == nil {
				if existing.WorkspaceID != wid {
					return ErrIdempotencyConflict
				}
				i, replayed = existing, true
				return nil
			}
			if !errors.Is(lookupErr, ErrNotFound) {
				return lookupErr
			}
			in, labels, err = normalizeCreateIssue(in)
			if err != nil {
				return err
			}
		}
		var seq, id int64
		pid, err := projectIDByKey(ctx, conn, wid, in.ProjectKey)
		if err != nil {
			return err
		}
		values := []any{wid, pid, in.Title, in.Description, in.Status, in.Priority, in.ParentID, labels}
		// 保留舊請求的雜湊，讓升級前的 request_id 仍可重播。
		if in.EstimateHours != nil || in.ActualHours != nil || in.StartedOn != nil || in.CompletedOn != nil {
			values = append(values, in.EstimateHours, in.ActualHours, in.StartedOn, in.CompletedOn)
		}
		if in.TokensClaude != nil || in.TokensCodex != nil || in.TokensAgy != nil {
			values = append(values, in.TokensClaude, in.TokensCodex, in.TokensAgy)
		}
		canonical, _ := json.Marshal(values)
		hash := fmt.Sprintf("%x", sha256.Sum256(canonical))
		if in.RequestID != nil {
			var existingID, existingWorkspace int64
			var existingHash string
			err = conn.QueryRowContext(ctx, `SELECT i.id,p.workspace_id,i.request_hash FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.request_id=?`, *in.RequestID).Scan(&existingID, &existingWorkspace, &existingHash)
			if err == nil {
				if existingWorkspace != wid || existingHash != hash {
					return ErrIdempotencyConflict
				}
				i, err = readIssue(ctx, conn, wid, existingID)
				replayed = true
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if in.ParentID != nil {
			var parentProject int64
			err = conn.QueryRowContext(ctx, `SELECT i.project_id FROM issues i JOIN projects p ON p.id=i.project_id WHERE i.id=? AND p.workspace_id=?`, *in.ParentID, wid).Scan(&parentProject)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if parentProject != pid {
				return ErrInvalidArgument
			}
		}
		for _, label := range labels {
			var id int64
			err = conn.QueryRowContext(ctx, "SELECT id FROM labels WHERE id=? AND workspace_id=?", label, wid).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		if err = conn.QueryRowContext(ctx, "UPDATE projects SET next_seq=next_seq+1 WHERE id=? RETURNING next_seq-1", pid).Scan(&seq); err != nil {
			return err
		}
		err = conn.QueryRowContext(ctx, `INSERT INTO issues(project_id,seq,title,description,status,priority,parent_id,request_id,request_hash,estimate_hours,actual_hours,started_on,completed_on,tokens_claude,tokens_codex,tokens_agy) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, pid, seq, in.Title, in.Description, in.Status, in.Priority, in.ParentID, in.RequestID, hash, in.EstimateHours, in.ActualHours, in.StartedOn, in.CompletedOn, in.TokensClaude, in.TokensCodex, in.TokensAgy).Scan(&id)
		if err != nil {
			return err
		}
		for _, label := range labels {
			if _, err = conn.ExecContext(ctx, "INSERT INTO issue_labels(issue_id,label_id) VALUES (?,?)", id, label); err != nil {
				return err
			}
		}
		identifier, _ := json.Marshal((Issue{ProjectKey: in.ProjectKey, Seq: seq}).Identifier())
		if _, err = conn.ExecContext(ctx, "INSERT INTO activity(issue_id,actor,field,new_value) VALUES (?,?,'created',?)", id, actor, string(identifier)); err != nil {
			return err
		}
		if imported != nil {
			if err = writeImport(ctx, conn, id, imported); err != nil {
				return err
			}
		}
		i, err = readIssue(ctx, conn, wid, id)
		return err
	})
	return i, replayed, err
}
