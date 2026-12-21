CREATE TABLE oauth_grants (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    grant_id TEXT NOT NULL UNIQUE,
    client_id TEXT NOT NULL,
    client_name TEXT NOT NULL,
    created_at TEXT NOT NULL,
    last_used_at TEXT
);

INSERT INTO oauth_grants(grant_id,client_id,client_name,created_at)
SELECT grant_id,client_id,client_name,MIN(created_at)
FROM oauth_refresh_tokens
WHERE grant_id IS NOT NULL
GROUP BY grant_id
ORDER BY MIN(created_at),grant_id;
