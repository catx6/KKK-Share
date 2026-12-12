
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS network_prefix text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS site_visitors (
  day date NOT NULL,
  visitor_hash text NOT NULL,
  PRIMARY KEY (day, visitor_hash)
);
CREATE TABLE IF NOT EXISTS daily_transfers (
  day date PRIMARY KEY,
  ready_count bigint NOT NULL CHECK (ready_count > 0)
);

CREATE TABLE IF NOT EXISTS telegram_challenges (
  browser_hash text PRIMARY KEY,
  code_hash text UNIQUE NOT NULL,
  expected_username text NOT NULL,
  telegram_id bigint,
  verified_username text,
  failures smallint NOT NULL DEFAULT 0 CHECK (failures BETWEEN 0 AND 5),
  expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS telegram_challenges_expiry ON telegram_challenges (expires_at);

CREATE TABLE IF NOT EXISTS accounts (
  id text PRIMARY KEY,
  telegram_id bigint UNIQUE NOT NULL,
  telegram_username text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS accounts_created ON accounts (created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS account_sessions (
  token_hash text PRIMARY KEY,
  account_id text NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS account_sessions_expiry ON account_sessions (expires_at);
