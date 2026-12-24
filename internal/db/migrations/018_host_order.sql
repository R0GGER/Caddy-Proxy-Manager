ALTER TABLE users ADD COLUMN host_sort TEXT NOT NULL DEFAULT '';

ALTER TABLE proxy_hosts ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
ALTER TABLE redirect_hosts ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
ALTER TABLE file_hosts ADD COLUMN position INTEGER NOT NULL DEFAULT 0;

UPDATE proxy_hosts SET position = (SELECT COUNT(*) FROM proxy_hosts p
    WHERE p.domains < proxy_hosts.domains OR (p.domains = proxy_hosts.domains AND p.id <= proxy_hosts.id));
UPDATE redirect_hosts SET position = (SELECT COUNT(*) FROM redirect_hosts p
    WHERE p.domains < redirect_hosts.domains OR (p.domains = redirect_hosts.domains AND p.id <= redirect_hosts.id));
UPDATE file_hosts SET position = (SELECT COUNT(*) FROM file_hosts p
    WHERE p.domains < file_hosts.domains OR (p.domains = file_hosts.domains AND p.id <= file_hosts.id));

CREATE TABLE host_separators (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    host_type TEXT    NOT NULL,
    position  INTEGER NOT NULL DEFAULT 0,
    label     TEXT    NOT NULL DEFAULT '',
    color     TEXT    NOT NULL DEFAULT ''
);
