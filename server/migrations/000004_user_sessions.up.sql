-- Dashboard login sessions. The cookie holds a random token; only its
-- SHA-256 is stored, like device tokens.
CREATE TABLE user_sessions (
  token_hash text PRIMARY KEY,               -- hex SHA-256 of the session token
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX user_sessions_user_idx ON user_sessions (user_id);
CREATE INDEX user_sessions_expires_idx ON user_sessions (expires_at);
