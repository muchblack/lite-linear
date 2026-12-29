package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/muchblack/lite-linear/internal/store"
)

var labelColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

type Label struct {
	ID, WorkspaceID int64
	Name, Color     string
}

func (s *Service) CreateLabel(ctx context.Context, actor, workspace, name string, color *string) (Label, error) {
	name = strings.TrimSpace(name)
	if !validName(name, 50) {
		return Label{}, fmt.Errorf("%w: label name: must contain 1–50 Unicode characters", ErrInvalidArgument)
	}
	l := Label{Name: name, Color: "#6b7280"}
	if color != nil {
		if !labelColor.MatchString(*color) {
			return Label{}, fmt.Errorf("%w: label color: must match #RRGGBB", ErrInvalidArgument)
		}
		l.Color = strings.ToLower(*color)
	}
	err := store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		var err error
		l.WorkspaceID, err = workspaceID(ctx, conn, workspace)
		if err != nil {
			return err
		}
		err = conn.QueryRowContext(ctx, `INSERT INTO labels(workspace_id,name,color) VALUES (?,?,?) ON CONFLICT(workspace_id,name) DO NOTHING RETURNING id`, l.WorkspaceID, l.Name, l.Color).Scan(&l.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrKeyExists
		}
		return err
	})
	if err != nil {
		return Label{}, err
	}
	s.logCreated(ctx, actor, "label", workspace, "", l.Name)
	return l, nil
}

func (s *Service) ListLabels(ctx context.Context, workspace string) ([]Label, error) {
	id, err := workspaceID(ctx, s.db, workspace)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,color FROM labels l WHERE workspace_id = ?"+guestLabel(ctx, "l")+" ORDER BY name", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	labels := make([]Label, 0)
	for rows.Next() {
		l := Label{WorkspaceID: id}
		if err := rows.Scan(&l.ID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		labels = append(labels, l)
	}
	return labels, rows.Err()
}
