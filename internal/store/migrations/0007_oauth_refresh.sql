ALTER TABLE oauth_tokens ADD COLUMN grant_id TEXT;
CREATE INDEX oauth_tokens_grant ON oauth_tokens(grant_id);

CREATE TABLE oauth_refresh_tokens (
    hash TEXT PRIMARY KEY NOT NULL,
    grant_id TEXT NOT NULL,
    client_id TEXT NOT NULL,
    client_name TEXT NOT NULL,
    resource TEXT NOT NULL,
    used_at TEXT,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX oauth_refresh_tokens_grant ON oauth_refresh_tokens(grant_id);
