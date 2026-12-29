package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/muchblack/lite-linear/internal/store"
)

var ErrNotFound = errors.New("workspace not found")
var ErrKeyExists = errors.New("key already exists")
var projectKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

type Project struct {
	ID, WorkspaceID                    int64
	WorkspaceKey, Key, Name, CreatedAt string
	NameZh                             *string
	Public                             bool
}

func workspaceID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, key string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, "SELECT id FROM workspaces w WHERE key = ?"+guestWorkspace(ctx, "w"), key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, unavailable(ctx)
	}
	return id, err
}

func projectIDByKey(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID int64, key string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT candidate.id FROM (
		SELECT id,0 AS rank FROM projects WHERE workspace_id=? AND key=?
		UNION ALL
		SELECT project_id,1 FROM project_key_aliases WHERE workspace_id=? AND key=?
	) candidate JOIN projects gp ON gp.id=candidate.id WHERE 1=1`+guestProject(ctx, "gp")+` ORDER BY rank LIMIT 1`, workspaceID, key, workspaceID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, unavailable(ctx)
	}
	return id, err
}

func validName(name string, limit int) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) >= 1 && utf8.RuneCountInString(name) <= limit
}

func projectNameZh(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*value)
	if !validName(trimmed, 100) {
		return nil, fmt.Errorf("%w: project name_zh: must contain 1–100 Unicode characters", ErrInvalidArgument)
	}
	return &trimmed, nil
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Service) CreateProject(ctx context.Context, actor, workspace, key, name string, nameZh *string) (Project, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	name = strings.TrimSpace(name)
	if !projectKey.MatchString(key) {
		return Project{}, fmt.Errorf("%w: project key: must match [A-Z][A-Z0-9]{1,9}", ErrInvalidArgument)
	}
	if !validName(name, 100) {
		return Project{}, fmt.Errorf("%w: project name: must contain 1–100 Unicode characters", ErrInvalidArgument)
	}
	nameZh, err := projectNameZh(nameZh)
	if err != nil {
		return Project{}, err
	}
	p := Project{WorkspaceKey: workspace, Key: key, Name: name, NameZh: nameZh}
	err = store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		var err error
		p.WorkspaceID, err = workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		if _, err := projectIDByKey(ctx, conn, p.WorkspaceID, key); err == nil {
			return ErrKeyExists
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		err = conn.QueryRowContext(ctx, `INSERT INTO projects(workspace_id,key,name,name_zh) VALUES (?,?,?,?) ON CONFLICT(workspace_id,key) DO NOTHING RETURNING id,created_at`, p.WorkspaceID, key, name, nameZh).Scan(&p.ID, &p.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrKeyExists
		}
		return err
	})
	if err != nil {
		return Project{}, err
	}
	s.logCreated(ctx, actor, "project", p.WorkspaceKey, p.Key, p.Name)
	return p, nil
}

type UpdateProjectInput struct {
	Public    *bool
	Key       *string
	Name      *string
	NameZh    *string
	NameZhSet bool
}

func (s *Service) UpdateProject(ctx context.Context, actor, workspace, key string, in UpdateProjectInput) (Project, error) {
	return s.updateProject(ctx, actor, workspace, func(ctx context.Context, conn *sql.Conn, workspaceID int64) (int64, error) {
		return projectIDByKey(ctx, conn, workspaceID, strings.ToUpper(strings.TrimSpace(key)))
	}, in)
}

func (s *Service) UpdateProjectByID(ctx context.Context, actor, workspace, id string, in UpdateProjectInput) (Project, error) {
	return s.updateProject(ctx, actor, workspace, func(_ context.Context, _ *sql.Conn, _ int64) (int64, error) {
		projectID, err := decimalID(id)
		if err != nil {
			return 0, ErrNotFound
		}
		return projectID, nil
	}, in)
}

func (s *Service) updateProject(ctx context.Context, actor, workspace string, locate func(context.Context, *sql.Conn, int64) (int64, error), in UpdateProjectInput) (Project, error) {
	if in.Key == nil && in.Name == nil && !in.NameZhSet && in.Public == nil {
		return Project{}, fmt.Errorf("%w: at least one of key, name, name_zh or public is required", ErrInvalidArgument)
	}
	if in.Key != nil {
		key := strings.ToUpper(strings.TrimSpace(*in.Key))
		if !projectKey.MatchString(key) {
			return Project{}, fmt.Errorf("%w: project key: must match [A-Z][A-Z0-9]{1,9}", ErrInvalidArgument)
		}
		in.Key = &key
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if !validName(name, 100) {
			return Project{}, fmt.Errorf("%w: project name: must contain 1–100 Unicode characters", ErrInvalidArgument)
		}
		in.Name = &name
	}
	nameZh, err := projectNameZh(in.NameZh)
	if err != nil {
		return Project{}, err
	}
	p := Project{WorkspaceKey: workspace}
	changed := false
	var oldKey string
	err = store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		var err error
		p.WorkspaceID, err = workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		p.ID, err = locate(ctx, conn, p.WorkspaceID)
		if err != nil {
			return err
		}
		err = conn.QueryRowContext(ctx, `SELECT key,name,created_at,name_zh,public FROM projects WHERE id=? AND workspace_id=?`, p.ID, p.WorkspaceID).Scan(&p.Key, &p.Name, &p.CreatedAt, &p.NameZh, &p.Public)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		oldKey = p.Key
		nextKey := p.Key
		if in.Key != nil {
			nextKey = *in.Key
		}
		name := p.Name
		if in.Name != nil {
			name = *in.Name
		}
		nextNameZh := nameZh
		if !in.NameZhSet {
			nextNameZh = p.NameZh
		}
		nextPublic := p.Public
		if in.Public != nil {
			nextPublic = *in.Public
		}
		if p.Key == nextKey && p.Name == name && equalPtr(p.NameZh, nextNameZh) && p.Public == nextPublic {
			return nil
		}
		if p.Key != nextKey {
			id, err := projectIDByKey(ctx, conn, p.WorkspaceID, nextKey)
			if err == nil && id != p.ID {
				return ErrKeyExists
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if _, err := conn.ExecContext(ctx, `DELETE FROM project_key_aliases WHERE workspace_id=? AND key=? AND project_id=?`, p.WorkspaceID, nextKey, p.ID); err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (?,?,?)`, p.WorkspaceID, p.Key, p.ID); err != nil {
				return err
			}
		}
		_, err = conn.ExecContext(ctx, `UPDATE projects SET key=?,name=?,name_zh=?,public=? WHERE id=?`, nextKey, name, nextNameZh, nextPublic, p.ID)
		if err == nil {
			p.Key = nextKey
			p.Name = name
			p.NameZh = nextNameZh
			p.Public = nextPublic
			changed = true
		}
		return err
	})
	if err != nil {
		return Project{}, err
	}
	if changed {
		var loggedNameZh any
		if p.NameZh != nil {
			loggedNameZh = *p.NameZh
		}
		s.logger.InfoContext(ctx, "Project 已更新", "actor", actor, "entity", "project", "workspace_key", workspace, "old_key", oldKey, "key", p.Key, "name", p.Name, "name_zh", loggedNameZh, "public", p.Public)
	}
	return p, nil
}

func (s *Service) ListProjects(ctx context.Context, workspace string) ([]Project, error) {
	id, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,key,name,created_at,name_zh,public FROM projects p WHERE workspace_id = ?"+guestProject(ctx, "p")+" ORDER BY key", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := make([]Project, 0)
	for rows.Next() {
		p := Project{WorkspaceID: id, WorkspaceKey: workspace}
		if err := rows.Scan(&p.ID, &p.Key, &p.Name, &p.CreatedAt, &p.NameZh, &p.Public); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}
