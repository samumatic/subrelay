-- 1: the person typed this address themselves, and nobody checked that it is
-- theirs. Single sign-on does not open such an account by its address.
ALTER TABLE users ADD COLUMN email_unproven INTEGER NOT NULL DEFAULT 0;

-- Older versions did not note who typed an address.
UPDATE users SET email_unproven = 1 WHERE is_admin = 0 AND password_hash IS NOT NULL AND oidc_subject IS NULL;
