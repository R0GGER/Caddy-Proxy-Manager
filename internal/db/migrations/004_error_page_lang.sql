-- Existing installs keep the Dutch built-in error pages they always had,
-- unless the first user picked a language.
INSERT OR IGNORE INTO global_settings (key, value)
SELECT 'error_page_lang', COALESCE(NULLIF((SELECT language FROM users ORDER BY id LIMIT 1), ''), 'nl')
WHERE EXISTS (SELECT 1 FROM users);
