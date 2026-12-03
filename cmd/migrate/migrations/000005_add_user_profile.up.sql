-- Public profile fields for users.
ALTER TABLE users ADD COLUMN IF NOT EXISTS username TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS bio TEXT NOT NULL DEFAULT '';

-- Backfill a unique, valid username for existing accounts.
UPDATE users
SET username = left(
        regexp_replace(lower(split_part(email, '@', 1)), '[^a-z0-9_]+', '_', 'g'),
        20
    ) || '_' || substr(replace(id::text, '-', ''), 1, 8)
WHERE username IS NULL;

ALTER TABLE users ALTER COLUMN username SET NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username_lower ON users (lower(username));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_username_format;
ALTER TABLE users ADD CONSTRAINT users_username_format
    CHECK (username ~ '^[a-z0-9_]{3,30}$');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_bio_length;
ALTER TABLE users ADD CONSTRAINT users_bio_length
    CHECK (char_length(bio) <= 280);
