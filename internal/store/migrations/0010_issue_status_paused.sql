-- foreign_keys: off
CREATE TEMP TABLE issues_sequence AS SELECT seq FROM sqlite_sequence WHERE name='issues';

CREATE TABLE issues_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id),
  seq INTEGER NOT NULL CHECK (seq >= 1),
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'todo'
    CHECK (status IN ('backlog', 'todo', 'in_progress', 'paused', 'done', 'canceled')),
  priority INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 4),
  parent_id INTEGER REFERENCES issues(id) ON DELETE SET NULL,
  version INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
  request_id TEXT UNIQUE,
  request_hash TEXT,
  archived_at TEXT,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  estimate_hours REAL,
  actual_hours REAL,
  started_on TEXT,
  completed_on TEXT,
  tokens_claude INTEGER,
  tokens_codex INTEGER,
  tokens_agy INTEGER,
  UNIQUE(project_id, seq),
  CHECK (parent_id IS NULL OR parent_id != id)
);
INSERT INTO issues_new SELECT * FROM issues;
DROP TABLE issues;
ALTER TABLE issues_new RENAME TO issues;

UPDATE sqlite_sequence SET seq=(SELECT seq FROM issues_sequence)
  WHERE name='issues' AND EXISTS (SELECT 1 FROM issues_sequence);
DROP TABLE issues_sequence;

CREATE INDEX idx_issues_project_status ON issues(project_id, status, archived_at);
CREATE INDEX idx_issues_parent ON issues(parent_id);
CREATE TRIGGER issues_fts_insert AFTER INSERT ON issues BEGIN
  INSERT INTO issues_fts(rowid, title, description)
    VALUES (new.id, new.title, new.description);
END;
CREATE TRIGGER issues_fts_update AFTER UPDATE OF title, description ON issues BEGIN
  INSERT INTO issues_fts(issues_fts, rowid, title, description)
    VALUES ('delete', old.id, old.title, old.description);
  INSERT INTO issues_fts(rowid, title, description)
    VALUES (new.id, new.title, new.description);
END;
CREATE TRIGGER issues_fts_delete AFTER DELETE ON issues BEGIN
  INSERT INTO issues_fts(issues_fts, rowid, title, description)
    VALUES ('delete', old.id, old.title, old.description);
END;
