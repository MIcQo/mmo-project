-- Phase 10: Operations
-- Add GM and moderation flags to accounts and characters.

ALTER TABLE accounts
    ADD COLUMN IF NOT EXISTS is_gm BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS is_banned BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS ban_reason TEXT NOT NULL DEFAULT '';

ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS is_gm BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX IF NOT EXISTS idx_accounts_is_gm ON accounts(is_gm);
CREATE INDEX IF NOT EXISTS idx_accounts_is_banned ON accounts(is_banned);
CREATE INDEX IF NOT EXISTS idx_characters_is_gm ON characters(is_gm);
