ALTER TABLE users ADD COLUMN can_login INTEGER NOT NULL DEFAULT 1;

CREATE TABLE user_groups (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    description TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);

CREATE TABLE user_group_members (
    group_id INTEGER NOT NULL REFERENCES user_groups (id) ON DELETE CASCADE,
    user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);

CREATE TABLE access_rules (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    description   TEXT    NOT NULL DEFAULT '',
    auth_mode     TEXT    NOT NULL DEFAULT 'none',
    password_hash TEXT    NOT NULL DEFAULT '',
    satisfy       TEXT    NOT NULL DEFAULT 'all',
    allow_ips     TEXT    NOT NULL DEFAULT '',
    deny_ips      TEXT    NOT NULL DEFAULT '',
    session_hours INTEGER NOT NULL DEFAULT 24,
    apply_all     INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

CREATE TABLE access_rule_users (
    rule_id INTEGER NOT NULL REFERENCES access_rules (id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (rule_id, user_id)
);

CREATE TABLE access_rule_groups (
    rule_id  INTEGER NOT NULL REFERENCES access_rules (id) ON DELETE CASCADE,
    group_id INTEGER NOT NULL REFERENCES user_groups (id) ON DELETE CASCADE,
    PRIMARY KEY (rule_id, group_id)
);

CREATE TABLE host_access_rules (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    rule_id   INTEGER NOT NULL REFERENCES access_rules (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, rule_id)
);

CREATE TABLE host_access_rule_exclusions (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    rule_id   INTEGER NOT NULL REFERENCES access_rules (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, rule_id)
);
