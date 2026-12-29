package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

type Service struct {
	db     *sql.DB
	logger *slog.Logger
	now    func() time.Time
}

func New(db *sql.DB, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{db: db, logger: logger, now: time.Now}
}

func (s *Service) logCreated(ctx context.Context, actor, entity, workspace, key, name string) {
	attrs := []any{"actor", actor, "entity", entity, "workspace_key", workspace, "name", name}
	if entity != "label" {
		attrs = append(attrs, "key", key)
	}
	s.logger.InfoContext(ctx, strings.ToUpper(entity[:1])+entity[1:]+" 已建立", attrs...)
}

type Workspace struct {
	ID                   int64
	Key, Name, CreatedAt string
}

var ErrInvalidArgument = errors.New("invalid argument")
var workspaceKey = regexp.MustCompile(`^[a-z][a-z0-9-]{1,29}$`)

func (s *Service) CreateWorkspace(ctx context.Context, actor, key, name string) (Workspace, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	name = strings.TrimSpace(name)
	if !workspaceKey.MatchString(key) {
		return Workspace{}, fmt.Errorf("%w: workspace key: must match [a-z][a-z0-9-]{1,29}", ErrInvalidArgument)
	}
	if !validName(name, 100) {
		return Workspace{}, fmt.Errorf("%w: workspace name: must contain 1–100 Unicode characters", ErrInvalidArgument)
	}
	w := Workspace{Key: key, Name: name}
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		err := conn.QueryRowContext(ctx, `INSERT INTO workspaces(key,name) VALUES (?,?)
			ON CONFLICT(key) DO NOTHING RETURNING id,created_at`, key, name).Scan(&w.ID, &w.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("workspace %w", ErrKeyExists)
		}
		return err
	})
	if err != nil {
		return Workspace{}, err
	}
	s.logCreated(ctx, actor, "workspace", w.Key, w.Key, w.Name)
	return w, nil
}

func (s *Service) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,key,name,created_at FROM workspaces w WHERE 1=1"+guestWorkspace(ctx, "w")+" ORDER BY key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workspaces := make([]Workspace, 0)
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Key, &w.Name, &w.CreatedAt); err != nil {
			return nil, err
		}
		workspaces = append(workspaces, w)
	}
	return workspaces, rows.Err()
}
