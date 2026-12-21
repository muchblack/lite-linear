CREATE TABLE project_key_aliases (
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id),
  key TEXT NOT NULL CHECK (length(key) BETWEEN 2 AND 10),
  project_id INTEGER NOT NULL REFERENCES projects(id),
  UNIQUE(workspace_id, key)
);
