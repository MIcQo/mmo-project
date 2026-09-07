-- Phase 9: Quests & Horses
-- Add horse_level to characters, and create character_quests table.

ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS horse_level INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS horse_riding BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS character_quests (
    char_id BIGINT NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
    quest_id INT NOT NULL,
    state INT NOT NULL DEFAULT 0,    -- 0: None/Available, 1: Active, 2: Completed
    progress INT NOT NULL DEFAULT 0, -- Kill or collection progress
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (char_id, quest_id)
);

CREATE INDEX IF NOT EXISTS idx_character_quests_char ON character_quests(char_id);
