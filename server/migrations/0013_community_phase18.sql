-- Phase 18: Community (Friends up to 100, Blocks up to 50)
CREATE TABLE IF NOT EXISTS character_friends (
    char_id BIGINT NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
    friend_name VARCHAR(32) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (char_id, friend_name)
);

CREATE TABLE IF NOT EXISTS character_blocks (
    char_id BIGINT NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
    blocked_name VARCHAR(32) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (char_id, blocked_name)
);
