-- Phase 8: PvP and Empires
-- Adds empire affiliation, alignment rating, and PK mode to characters.

ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS empire SMALLINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS alignment INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pk_mode SMALLINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_characters_empire ON characters(empire);
