-- Phase 15: Finish what phases 7-9 started
-- 1. Guild 7-day lockout tracking
ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS guild_left_at TIMESTAMPTZ;

-- 2. Track skill books read towards next master level
ALTER TABLE character_skills
    ADD COLUMN IF NOT EXISTS books_read SMALLINT NOT NULL DEFAULT 0;
