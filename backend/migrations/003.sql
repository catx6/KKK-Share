
ALTER TABLE transfers ADD COLUMN IF NOT EXISTS auto_approve boolean NOT NULL DEFAULT true;
ALTER TABLE transfers ALTER COLUMN auto_approve SET DEFAULT false;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS approved boolean NOT NULL DEFAULT true;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS approval_id text;
CREATE UNIQUE INDEX IF NOT EXISTS sessions_approval_id ON sessions(approval_id) WHERE approval_id IS NOT NULL;
