-- Which of the eight class-gender player models a character uses. Chosen at
-- creation and fixed for the character's life; there is no re-customise flow.
-- 0..7, validated on the server against world.PlayerAppearanceCount. Existing
-- rows default to 0 (warrior male).
ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS appearance SMALLINT NOT NULL DEFAULT 0;
