ALTER TABLE snippets ADD COLUMN badge_icon TEXT NOT NULL DEFAULT '';
ALTER TABLE header_sets ADD COLUMN badge_icon TEXT NOT NULL DEFAULT '';

CREATE TABLE host_badges (
    host_type          TEXT    NOT NULL,
    host_id            INTEGER NOT NULL,
    badge_type         TEXT    NOT NULL DEFAULT 'text',
    badge_text         TEXT    NOT NULL DEFAULT '',
    badge_bg           TEXT    NOT NULL DEFAULT '',
    badge_fg           TEXT    NOT NULL DEFAULT '',
    badge_style        TEXT    NOT NULL DEFAULT 'notification',
    badge_dot_color    TEXT    NOT NULL DEFAULT '',
    badge_dot_animated INTEGER NOT NULL DEFAULT 0,
    badge_icon         TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (host_type, host_id)
);
