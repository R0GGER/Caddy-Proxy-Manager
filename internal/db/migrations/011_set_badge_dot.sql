ALTER TABLE snippets ADD COLUMN badge_type         TEXT    NOT NULL DEFAULT 'text';
ALTER TABLE snippets ADD COLUMN badge_dot_color    TEXT    NOT NULL DEFAULT '';
ALTER TABLE snippets ADD COLUMN badge_dot_animated INTEGER NOT NULL DEFAULT 0;

ALTER TABLE header_sets ADD COLUMN badge_type         TEXT    NOT NULL DEFAULT 'text';
ALTER TABLE header_sets ADD COLUMN badge_dot_color    TEXT    NOT NULL DEFAULT '';
ALTER TABLE header_sets ADD COLUMN badge_dot_animated INTEGER NOT NULL DEFAULT 0;
