CREATE TABLE users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    email         TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    name          TEXT    NOT NULL DEFAULT '',
    password_hash TEXT    NOT NULL,
    is_admin      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);

CREATE TABLE proxy_hosts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    domains         TEXT    NOT NULL,
    scheme          TEXT    NOT NULL DEFAULT 'auto',
    upstream_scheme TEXT    NOT NULL DEFAULT 'http',
    destination     TEXT    NOT NULL,
    enabled         INTEGER NOT NULL DEFAULT 1,
    extra_config    TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE redirect_hosts (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    domains        TEXT    NOT NULL,
    scheme         TEXT    NOT NULL DEFAULT 'auto',
    forward_scheme TEXT    NOT NULL DEFAULT 'auto',
    target         TEXT    NOT NULL DEFAULT '',
    status_code    INTEGER NOT NULL DEFAULT 301,
    preserve_path  INTEGER NOT NULL DEFAULT 1,
    enabled        INTEGER NOT NULL DEFAULT 1,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);

CREATE TABLE header_sets (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    body        TEXT    NOT NULL DEFAULT '',
    apply_all   INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE snippets (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    body        TEXT    NOT NULL DEFAULT '',
    apply_all   INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE host_header_sets (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    set_id    INTEGER NOT NULL REFERENCES header_sets (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, set_id)
);

CREATE TABLE host_snippets (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    set_id    INTEGER NOT NULL REFERENCES snippets (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, set_id)
);

CREATE TABLE host_plugins (
    host_type  TEXT    NOT NULL,
    host_id    INTEGER NOT NULL,
    plugin_key TEXT    NOT NULL,
    PRIMARY KEY (host_type, host_id, plugin_key)
);

CREATE TABLE global_settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL DEFAULT ''
);

CREATE TABLE plugins (
    key      TEXT PRIMARY KEY,
    enabled  INTEGER NOT NULL DEFAULT 0,
    settings TEXT    NOT NULL DEFAULT '{}'
);

CREATE TABLE config_history (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    caddyfile  TEXT    NOT NULL,
    note       TEXT    NOT NULL DEFAULT '',
    user_id    INTEGER,
    created_at INTEGER NOT NULL
);

INSERT INTO global_settings (key, value) VALUES ('admin_listen', '0.0.0.0:2019');

INSERT INTO header_sets (name, description, body, apply_all, created_at, updated_at) VALUES (
    'sec_headers',
    'Security headers (HSTS, nosniff, frame options, ...)',
    'header {
	Strict-Transport-Security "max-age=31536000; includeSubDomains; preload"
	X-Content-Type-Options "nosniff"
	X-Frame-Options "SAMEORIGIN"
	Content-Security-Policy "upgrade-insecure-requests"
	Referrer-Policy "strict-origin-when-cross-origin"
	Permissions-Policy interest-cohort=()
	-Server
	-X-Powered-By
	-Via
}',
    0, strftime('%s', 'now'), strftime('%s', 'now')
);

INSERT INTO snippets (name, description, body, apply_all, created_at, updated_at) VALUES (
    'compression',
    'zstd + gzip compressie',
    'encode zstd gzip',
    0, strftime('%s', 'now'), strftime('%s', 'now')
);
