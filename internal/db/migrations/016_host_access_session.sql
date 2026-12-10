CREATE TABLE host_access_sessions (
    host_type     TEXT    NOT NULL,
    host_id       INTEGER NOT NULL,
    session_hours INTEGER NOT NULL DEFAULT 0,
    remember      TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (host_type, host_id)
);
