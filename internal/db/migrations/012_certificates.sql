CREATE TABLE custom_certificates (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL,
    cert_pem   TEXT    NOT NULL,
    chain_pem  TEXT    NOT NULL DEFAULT '',
    key_pem    TEXT    NOT NULL,
    domains    TEXT    NOT NULL DEFAULT '',
    issuer     TEXT    NOT NULL DEFAULT '',
    not_before INTEGER NOT NULL DEFAULT 0,
    not_after  INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE host_certificates (
    host_type      TEXT    NOT NULL,
    host_id        INTEGER NOT NULL,
    certificate_id INTEGER NOT NULL REFERENCES custom_certificates (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id)
);
