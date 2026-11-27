CREATE TABLE host_header_set_exclusions (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    set_id    INTEGER NOT NULL REFERENCES header_sets (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, set_id)
);

CREATE TABLE host_snippet_exclusions (
    host_type TEXT    NOT NULL,
    host_id   INTEGER NOT NULL,
    set_id    INTEGER NOT NULL REFERENCES snippets (id) ON DELETE CASCADE,
    PRIMARY KEY (host_type, host_id, set_id)
);

CREATE TABLE host_plugin_exclusions (
    host_type  TEXT    NOT NULL,
    host_id    INTEGER NOT NULL,
    plugin_key TEXT    NOT NULL,
    PRIMARY KEY (host_type, host_id, plugin_key)
);
