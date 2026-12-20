CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  role TEXT NOT NULL CHECK (role IN ('owner','guest')),
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);
-- Data (posts, conversations) belongs to a principal row. A guest session is its own
-- principal; every owner login points at the single 'owner' row, so logging out or
-- in on another device keeps the owner's posts and scheduled reminders.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS principal TEXT REFERENCES sessions(id) ON DELETE CASCADE;
INSERT INTO sessions (id, role, created_at, expires_at)
VALUES ('owner', 'owner', now(), '9999-12-31T00:00:00Z') ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS posts (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  content TEXT NOT NULL,
  language TEXT NOT NULL CHECK (language IN ('zh','en')),
  status TEXT NOT NULL CHECK (status IN ('draft','scheduled','notifying','notified','posted','failed')),
  publish_at timestamptz,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at timestamptz,
  claimed_at timestamptz,
  last_error TEXT NOT NULL DEFAULT '',
  notified_at timestamptz,
  posted_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);
ALTER TABLE posts ADD COLUMN IF NOT EXISTS card JSONB;
CREATE INDEX IF NOT EXISTS posts_due ON posts(status, publish_at);
CREATE INDEX IF NOT EXISTS posts_session ON posts(session_id, updated_at);

CREATE TABLE IF NOT EXISTS conversations (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  messages_json TEXT NOT NULL DEFAULT '[]',
  pending_results_json TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL CHECK (status IN ('idle','running','awaiting_approval')),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS pending_actions (
  id TEXT PRIMARY KEY,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  tool_use_id TEXT NOT NULL,
  tool_name TEXT NOT NULL,
  input_json TEXT NOT NULL,
  seq INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected')),
  reject_reason TEXT NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL,
  decided_at timestamptz
);

CREATE TABLE IF NOT EXISTS usage_counters (
  scope TEXT NOT NULL,
  day DATE NOT NULL,
  count INTEGER NOT NULL,
  PRIMARY KEY (scope, day)
);
