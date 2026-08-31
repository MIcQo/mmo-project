-- Accounts: credentials only. Password is bcrypt, never plaintext, never in Redis.
CREATE TABLE IF NOT EXISTS accounts (
    id            BIGSERIAL PRIMARY KEY,
    username      TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS characters (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    name        TEXT        NOT NULL UNIQUE,
    map_id      INT         NOT NULL DEFAULT 1,
    x           REAL        NOT NULL,
    y           REAL        NOT NULL,
    level       INT         NOT NULL DEFAULT 1,
    hp          INT         NOT NULL DEFAULT 100,
    max_hp      INT         NOT NULL DEFAULT 100,
    exp         BIGINT      NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_played TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS characters_account_id_idx ON characters (account_id);

-- One row per physical item in the world. `vnum` references a definition in
-- server/data/protos/items.yaml -- item *definitions* are content, not data.
-- An instance is either in a character's inventory (owner_char_id + slot set)
-- or lying on the ground (a matching ground_items row). Never both.
CREATE TABLE IF NOT EXISTS item_instances (
    id            BIGSERIAL PRIMARY KEY,
    vnum          INT         NOT NULL,
    count         INT         NOT NULL DEFAULT 1 CHECK (count > 0),
    owner_char_id BIGINT      REFERENCES characters (id) ON DELETE CASCADE,
    slot          SMALLINT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT item_owner_slot_together CHECK (
        (owner_char_id IS NULL AND slot IS NULL) OR
        (owner_char_id IS NOT NULL AND slot IS NOT NULL)
    )
);

-- The database, not application code, refuses two items in one inventory slot.
CREATE UNIQUE INDEX IF NOT EXISTS item_instances_owner_slot_uniq
    ON item_instances (owner_char_id, slot)
    WHERE owner_char_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS item_instances_owner_idx
    ON item_instances (owner_char_id)
    WHERE owner_char_id IS NOT NULL;

-- Drops lying on the ground. Written inside the same transaction as the
-- item_instances row on mob death, so a drop the client can see is already
-- durable. Deleted (with RETURNING as the race arbiter) on pickup.
CREATE TABLE IF NOT EXISTS ground_items (
    id               BIGSERIAL PRIMARY KEY,
    item_instance_id BIGINT      NOT NULL UNIQUE REFERENCES item_instances (id) ON DELETE CASCADE,
    map_id           INT         NOT NULL,
    x                REAL        NOT NULL,
    y                REAL        NOT NULL,
    spawned_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Written but NOT enforced at MVP: there is no expiry sweeper. Adding one
    -- with a short TTL would make the restart-durability tests timing-dependent.
    expires_at       TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS ground_items_map_idx ON ground_items (map_id);
