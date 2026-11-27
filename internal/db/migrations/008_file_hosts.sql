CREATE TABLE file_hosts (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    domains    TEXT    NOT NULL,
    scheme     TEXT    NOT NULL DEFAULT 'auto',
    folder     TEXT    NOT NULL DEFAULT '',
    browse     INTEGER NOT NULL DEFAULT 1,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

INSERT OR IGNORE INTO global_settings (key, value) VALUES ('file_server_root', '/file_server');
