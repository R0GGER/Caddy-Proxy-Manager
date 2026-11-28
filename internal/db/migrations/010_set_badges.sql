ALTER TABLE snippets ADD COLUMN badge_text  TEXT NOT NULL DEFAULT '';
ALTER TABLE snippets ADD COLUMN badge_bg    TEXT NOT NULL DEFAULT '';
ALTER TABLE snippets ADD COLUMN badge_fg    TEXT NOT NULL DEFAULT '';
ALTER TABLE snippets ADD COLUMN badge_style TEXT NOT NULL DEFAULT 'notification';

ALTER TABLE header_sets ADD COLUMN badge_text  TEXT NOT NULL DEFAULT '';
ALTER TABLE header_sets ADD COLUMN badge_bg    TEXT NOT NULL DEFAULT '';
ALTER TABLE header_sets ADD COLUMN badge_fg    TEXT NOT NULL DEFAULT '';
ALTER TABLE header_sets ADD COLUMN badge_style TEXT NOT NULL DEFAULT 'notification';
