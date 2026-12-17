-- Machine tokens: bearer credentials for scripts and AI clients. Only the
-- SHA-256 of a token is stored; the token itself is shown once, when it is made.
CREATE TABLE machine_tokens (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash   TEXT NOT NULL UNIQUE,
    description  TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    expires_at   TEXT,
    revoked_at   TEXT,
    last_used_at TEXT
);

CREATE TABLE machine_token_scopes (
    token_id INTEGER NOT NULL REFERENCES machine_tokens(id) ON DELETE CASCADE,
    scope    TEXT NOT NULL,
    PRIMARY KEY (token_id, scope)
);
