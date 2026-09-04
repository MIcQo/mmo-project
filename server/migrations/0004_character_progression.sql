-- Progression state. level and exp have existed since 0001 but were never
-- written after creation; from now on both are, and the columns below join
-- them. max_hp and max_sp are the derived maxima cached on the row so the
-- character list can show them without recomputing.
ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS st               INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ht               INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS dx               INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS iq               INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS status_points    INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS sp               INT    NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_sp           INT    NOT NULL DEFAULT 0,
    -- Monotonic per-character counter carried by every progress write
    -- (level-up, stat allocation, logout, shutdown). The write applies only
    -- when its version is newer than the row's, so two in-flight writes for one
    -- character cannot land out of order however the worker pool schedules them.
    ADD COLUMN IF NOT EXISTS progress_version BIGINT NOT NULL DEFAULT 0;

-- Backfill. No row has ever levelled or allocated (nothing wrote level or exp
-- before this migration), so every existing character is exactly its class
-- base. class = appearance / 2 mirrors world.ClassOf and CharSelect.gd. The
-- numbers are a snapshot of server/data/protos/classes.yaml as of this
-- migration: once written, the row is the authority, exactly as it is for a
-- character created after it, so a later tuning change to that file does not
-- rewrite anyone.
UPDATE characters SET
    st     = CASE appearance / 2 WHEN 0 THEN 6   WHEN 1 THEN 4   WHEN 2 THEN 5   ELSE 3   END,
    ht     = CASE appearance / 2 WHEN 0 THEN 4   WHEN 1 THEN 3   WHEN 2 THEN 3   ELSE 4   END,
    dx     = CASE appearance / 2 WHEN 0 THEN 3   WHEN 1 THEN 6   WHEN 2 THEN 3   ELSE 3   END,
    iq     = CASE appearance / 2 WHEN 0 THEN 3   WHEN 1 THEN 3   WHEN 2 THEN 5   ELSE 6   END,
    max_hp = CASE appearance / 2 WHEN 0 THEN 796 WHEN 1 THEN 806 WHEN 2 THEN 806 ELSE 896 END,
    max_sp = CASE appearance / 2 WHEN 0 THEN 304 WHEN 1 THEN 304 WHEN 2 THEN 344 ELSE 364 END,
    level = 1,
    exp = 0,
    status_points = 0
WHERE st = 0 AND ht = 0 AND dx = 0 AND iq = 0;

-- A pre-migration character carries hp <= 100 against a maximum in the
-- hundreds. Start everyone full rather than at a sliver.
UPDATE characters SET hp = max_hp, sp = max_sp;
