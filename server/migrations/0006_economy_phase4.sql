-- Phase 4: Economy (Yang, equipment slots, item instance state)

-- 4a. Yang (characters.gold)
ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS gold BIGINT NOT NULL DEFAULT 0 CHECK (gold >= 0);

-- 4b. Equipment slots and storage windows
-- 0 = INVENTORY, 1 = EQUIPMENT, 2 = STORAGE
ALTER TABLE item_instances
    ADD COLUMN IF NOT EXISTS "window" SMALLINT NOT NULL DEFAULT 0 CHECK ("window" >= 0 AND "window" <= 2);

-- Drop the old inventory-only unique index and recreate over (owner_char_id, "window", slot)
DROP INDEX IF EXISTS item_instances_owner_slot_uniq;

CREATE UNIQUE INDEX IF NOT EXISTS item_instances_owner_window_slot_uniq
    ON item_instances (owner_char_id, "window", slot)
    WHERE owner_char_id IS NOT NULL;

-- 4d. Item instance state: refine level (+0..+9), 3 sockets, up to 5 bonus affixes
ALTER TABLE item_instances
    ADD COLUMN IF NOT EXISTS refine_level SMALLINT NOT NULL DEFAULT 0 CHECK (refine_level >= 0 AND refine_level <= 9),
    ADD COLUMN IF NOT EXISTS socket0 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS socket1 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS socket2 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_type0 SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_value0 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_type1 SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_value1 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_type2 SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_value2 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_type3 SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_value3 INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_type4 SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS attr_value4 INT NOT NULL DEFAULT 0;
