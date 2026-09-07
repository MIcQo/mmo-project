-- Phase 5: Skills and classes (characters.job, characters.skill_points, character_skills)

ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS job SMALLINT NOT NULL DEFAULT 0 CHECK (job >= 0 AND job <= 2),
    ADD COLUMN IF NOT EXISTS skill_points INT NOT NULL DEFAULT 0 CHECK (skill_points >= 0);

CREATE TABLE IF NOT EXISTS character_skills (
    char_id      BIGINT   NOT NULL REFERENCES characters (id) ON DELETE CASCADE,
    skill_vnum   INT      NOT NULL,
    level        SMALLINT NOT NULL DEFAULT 1 CHECK (level >= 0 AND level <= 40),
    mastery      SMALLINT NOT NULL DEFAULT 0 CHECK (mastery >= 0 AND mastery <= 3),
    last_read_at TIMESTAMPTZ,
    PRIMARY KEY (char_id, skill_vnum)
);

CREATE INDEX IF NOT EXISTS character_skills_char_idx ON character_skills (char_id);

-- Backfill: characters at level 5+ gain 1 skill point per level beyond level 4
UPDATE characters SET skill_points = GREATEST(0, (level - 4)) WHERE level >= 5 AND skill_points = 0;
