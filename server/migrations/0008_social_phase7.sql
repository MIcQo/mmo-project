-- Phase 7: Social (Guilds, guild members, character guild association)

CREATE TABLE IF NOT EXISTS guilds (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT        NOT NULL UNIQUE,
    master_id   BIGINT      NOT NULL REFERENCES characters (id) ON DELETE RESTRICT,
    level       SMALLINT    NOT NULL DEFAULT 1 CHECK (level >= 1 AND level <= 20),
    exp         BIGINT      NOT NULL DEFAULT 0 CHECK (exp >= 0),
    gold        BIGINT      NOT NULL DEFAULT 0 CHECK (gold >= 0),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS guild_members (
    guild_id    BIGINT      NOT NULL REFERENCES guilds (id) ON DELETE CASCADE,
    char_id     BIGINT      NOT NULL UNIQUE REFERENCES characters (id) ON DELETE CASCADE,
    rank        SMALLINT    NOT NULL DEFAULT 1 CHECK (rank >= 1 AND rank <= 3),
    joined_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (guild_id, char_id)
);

CREATE INDEX IF NOT EXISTS guild_members_char_idx ON guild_members (char_id);

ALTER TABLE characters
    ADD COLUMN IF NOT EXISTS guild_id BIGINT REFERENCES guilds (id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS characters_guild_id_idx ON characters (guild_id);
