package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/muchblack/lite-linear/internal/store"
)

const OAuthTime = "2006-01-02 15:04:05"

type oauthGrantNotFound int64

func (id oauthGrantNotFound) Error() string {
	return fmt.Sprintf("OAuth 授權 %d 不存在或已失效", id)
}

func (oauthGrantNotFound) Unwrap() error { return ErrNotFound }

type OAuthGrant struct {
	ID                    int64
	ClientName, CreatedAt string
	LastUsedAt            sql.NullString
}

const activeOAuthGrant = `(EXISTS (SELECT 1 FROM oauth_tokens a WHERE a.grant_id=oauth_grants.grant_id AND a.expires_at>?) OR EXISTS (SELECT 1 FROM oauth_refresh_tokens r WHERE r.grant_id=oauth_grants.grant_id AND r.used_at IS NULL AND r.expires_at>?))`

func (s *Service) ListOAuthGrants(ctx context.Context) ([]OAuthGrant, error) {
	now := s.now().UTC().Format(OAuthTime)
	rows, err := s.db.QueryContext(ctx, `SELECT id,client_name,created_at,last_used_at FROM oauth_grants WHERE `+activeOAuthGrant+` ORDER BY id`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grants := make([]OAuthGrant, 0)
	for rows.Next() {
		var grant OAuthGrant
		if err := rows.Scan(&grant.ID, &grant.ClientName, &grant.CreatedAt, &grant.LastUsedAt); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, rows.Err()
}

func (s *Service) RevokeOAuthGrant(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("%w: id must be positive", ErrInvalidArgument)
	}
	now := s.now().UTC().Format(OAuthTime)
	return store.WithTx(ctx, s.db, func(conn *sql.Conn) error {
		var grantID string
		if err := conn.QueryRowContext(ctx, `SELECT grant_id FROM oauth_grants WHERE id=? AND `+activeOAuthGrant, id, now, now).Scan(&grantID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return oauthGrantNotFound(id)
			}
			return err
		}
		return RevokeOAuthGrantChain(ctx, conn, grantID)
	})
}

// RevokeOAuthGrantChain runs within the caller's transaction, including on refresh replay.
func RevokeOAuthGrantChain(ctx context.Context, conn *sql.Conn, grantID string) error {
	for _, table := range []string{"oauth_tokens", "oauth_refresh_tokens", "oauth_grants"} {
		if _, err := conn.ExecContext(ctx, `DELETE FROM `+table+` WHERE grant_id=?`, grantID); err != nil {
			return err
		}
	}
	return nil
}
