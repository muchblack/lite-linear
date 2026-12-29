package service

import (
	"context"
	"errors"
	"fmt"
)

type guestKey struct{}

var ErrGuestUnavailable = errors.New("guest resource unavailable")

// GuestContext 由認證層設定一次；列表與查詢輔助函式都從同一個範圍讀取權限。
func GuestContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, guestKey{}, true)
}

func guest(ctx context.Context) bool { return ctx.Value(guestKey{}) == true }

func publicProject(alias string) string { return alias + ".public=1" }

func visibleIssue(issue, project string) string {
	return publicProject(project) + " AND " + issue + ".archived_at IS NULL"
}

// 空字串代表完整權限；訪客的條件必須放進 SQL，才能在分頁之前排除隱藏資料。
func guestProject(ctx context.Context, alias string) string {
	if guest(ctx) {
		return " AND " + publicProject(alias)
	}
	return ""
}

func guestIssue(ctx context.Context, issue, project string) string {
	if guest(ctx) {
		return " AND " + visibleIssue(issue, project)
	}
	return ""
}

func guestWorkspace(ctx context.Context, alias string) string {
	if guest(ctx) {
		return " AND EXISTS (SELECT 1 FROM projects gp WHERE gp.workspace_id=" + alias + ".id AND " + publicProject("gp") + ")"
	}
	return ""
}

func guestLabel(ctx context.Context, alias string) string {
	if guest(ctx) {
		return " AND EXISTS (SELECT 1 FROM issue_labels gil JOIN issues gi ON gi.id=gil.issue_id JOIN projects gp ON gp.id=gi.project_id WHERE gil.label_id=" + alias + ".id AND " + visibleIssue("gi", "gp") + ")"
	}
	return ""
}

func unavailable(ctx context.Context) error {
	if guest(ctx) {
		return ErrGuestUnavailable
	}
	return ErrNotFound
}

func issueListSelect(ctx context.Context) string {
	if !guest(ctx) {
		return issueSelect
	}
	// SQL 遮蔽工時、用量與不可見的父票券；日期和 JSON 欄位集合保持原樣。
	return fmt.Sprintf(`SELECT i.id,p.workspace_id,w.key,i.project_id,p.key,i.seq,i.title,i.description,i.status,i.priority,
		(SELECT parent.id FROM issues parent JOIN projects pp ON pp.id=parent.project_id WHERE parent.id=i.parent_id AND %s),
		i.version,i.archived_at,i.created_at,i.updated_at,NULL,NULL,i.started_on,i.completed_on,NULL,NULL,NULL
		FROM issues i JOIN projects p ON p.id=i.project_id JOIN workspaces w ON w.id=p.workspace_id`, visibleIssue("parent", "pp"))
}
