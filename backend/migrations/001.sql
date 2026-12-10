CREATE TABLE IF NOT EXISTS transfers (
  id text PRIMARY KEY, nickname text NOT NULL, owner_hash text NOT NULL,
  code_hash text, code_expires timestamptz, link_hash text UNIQUE, password_hash bytea,
  kind text NOT NULL CHECK (kind IN ('file','text')), name text NOT NULL,
  size bigint NOT NULL CHECK (size > 0), sha256 text, body text,
  state text NOT NULL CHECK (state IN ('created','uploading','scanning','ready','paused','failed','deleted')),
  generation integer NOT NULL DEFAULT 0, claims integer NOT NULL DEFAULT 0,
  max_claims integer NOT NULL CHECK (max_claims BETWEEN 0 AND 100),
  ttl integer NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS transfers_code ON transfers(code_hash) WHERE code_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS transfers_expiry ON transfers(expires_at);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash text PRIMARY KEY, transfer_id text NOT NULL REFERENCES transfers(id) ON DELETE CASCADE,
  generation integer NOT NULL, claimed boolean NOT NULL DEFAULT false, expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_transfer ON sessions(transfer_id);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires_at);
CREATE TABLE IF NOT EXISTS events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  transfer_id text NOT NULL REFERENCES transfers(id) ON DELETE CASCADE,
  event text NOT NULL, occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS events_by_transfer ON events(transfer_id,id DESC);
CREATE TABLE IF NOT EXISTS abuse_reports (
  transfer_id text PRIMARY KEY REFERENCES transfers(id) ON DELETE CASCADE,
  reason text NOT NULL CHECK (reason IN ('malware','illegal','other')),
  created_at timestamptz NOT NULL DEFAULT now()
);
