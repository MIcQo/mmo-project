package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrGuildNotFound    = errors.New("guild not found")
	ErrAlreadyInGuild   = errors.New("already in a guild")
	ErrGuildNameTaken   = errors.New("guild name already taken")
	ErrGuildLevelTooLow = errors.New("level 40 required to create a guild")
	ErrNotGuildLeader   = errors.New("not the guild leader")
	ErrGuildFull        = errors.New("guild is full (max 90 members)")
	ErrGuildLockout     = errors.New("cannot join or create a guild within 7 days of leaving one")
)

type GuildMember struct {
	GuildID  int64
	CharID   int64
	Name     string
	Level    uint16
	Rank     uint8
	JoinedAt time.Time
}

type GuildData struct {
	ID        int64
	Name      string
	MasterID  int64
	Level     uint8
	Exp       int64
	Gold      int64
	CreatedAt time.Time
	Members   []GuildMember
}

// CreateGuild creates a new guild with master as leader.
func CreateGuild(ctx context.Context, pool *pgxpool.Pool, masterID int64, guildName string, cost uint64) (*GuildData, error) {
	name := strings.TrimSpace(guildName)
	if len(name) < 2 || len(name) > 24 {
		return nil, errors.New("invalid guild name length (2-24 chars)")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var level int
	var gold int64
	var currentGuildID *int64
	var guildLeftAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT level, gold, guild_id, guild_left_at
		FROM characters
		WHERE id = $1
		FOR UPDATE`, masterID).Scan(&level, &gold, &currentGuildID, &guildLeftAt)
	if err != nil {
		return nil, fmt.Errorf("lock master %d: %w", masterID, err)
	}

	if currentGuildID != nil {
		return nil, ErrAlreadyInGuild
	}
	if guildLeftAt != nil && time.Since(*guildLeftAt) < 7*24*time.Hour {
		return nil, ErrGuildLockout
	}
	if level < 40 {
		return nil, ErrGuildLevelTooLow
	}
	if gold < int64(cost) {
		return nil, ErrInsufficient
	}

	if _, err := tx.Exec(ctx, `UPDATE characters SET gold = gold - $2, last_played = now() WHERE id = $1`, masterID, cost); err != nil {
		return nil, err
	}

	var guildID int64
	var createdAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO guilds (name, master_id, level, exp, gold)
		VALUES ($1, $2, 1, 0, 0)
		RETURNING id, created_at`, name, masterID).Scan(&guildID, &createdAt)
	if isUniqueViolation(err) {
		return nil, ErrGuildNameTaken
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `INSERT INTO guild_members (guild_id, char_id, rank) VALUES ($1, $2, 3)`, guildID, masterID); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE characters SET guild_id = $1 WHERE id = $2`, guildID, masterID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return LoadGuild(ctx, pool, guildID)
}

// AddGuildMember adds a player to a guild.
func AddGuildMember(ctx context.Context, pool *pgxpool.Pool, guildID, charID int64, rank uint8) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var memberCount int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM guild_members WHERE guild_id = $1`, guildID).Scan(&memberCount)
	if err != nil {
		return fmt.Errorf("count guild members %d: %w", guildID, err)
	}
	if memberCount >= 90 {
		return ErrGuildFull
	}

	var currentGuildID *int64
	var guildLeftAt *time.Time
	err = tx.QueryRow(ctx, `SELECT guild_id, guild_left_at FROM characters WHERE id = $1 FOR UPDATE`, charID).Scan(&currentGuildID, &guildLeftAt)
	if err != nil {
		return fmt.Errorf("lock character %d: %w", charID, err)
	}
	if currentGuildID != nil {
		return ErrAlreadyInGuild
	}
	if guildLeftAt != nil && time.Since(*guildLeftAt) < 7*24*time.Hour {
		return ErrGuildLockout
	}

	if _, err := tx.Exec(ctx, `INSERT INTO guild_members (guild_id, char_id, rank) VALUES ($1, $2, $3)`, guildID, charID, rank); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE characters SET guild_id = $1 WHERE id = $2`, guildID, charID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// RemoveGuildMember removes a player from a guild.
func RemoveGuildMember(ctx context.Context, pool *pgxpool.Pool, guildID, charID int64) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM guild_members WHERE guild_id = $1 AND char_id = $2`, guildID, charID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE characters SET guild_id = NULL, guild_left_at = now() WHERE id = $1 AND guild_id = $2`, charID, guildID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// DisbandGuild removes the guild completely if caller is the master.
func DisbandGuild(ctx context.Context, pool *pgxpool.Pool, guildID, masterID int64) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var actualMaster int64
	err = tx.QueryRow(ctx, `SELECT master_id FROM guilds WHERE id = $1 FOR UPDATE`, guildID).Scan(&actualMaster)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrGuildNotFound
	}
	if err != nil {
		return err
	}
	if actualMaster != masterID {
		return ErrNotGuildLeader
	}

	if _, err := tx.Exec(ctx, `UPDATE characters SET guild_id = NULL WHERE guild_id = $1`, guildID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM guilds WHERE id = $1`, guildID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// LoadGuild loads a guild and its members.
func LoadGuild(ctx context.Context, pool *pgxpool.Pool, guildID int64) (*GuildData, error) {
	var g GuildData
	var lvl int16
	err := pool.QueryRow(ctx, `
		SELECT id, name, master_id, level, exp, gold, created_at
		FROM guilds WHERE id = $1`, guildID).Scan(&g.ID, &g.Name, &g.MasterID, &lvl, &g.Exp, &g.Gold, &g.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrGuildNotFound
	}
	if err != nil {
		return nil, err
	}
	g.Level = uint8(lvl)

	rows, err := pool.Query(ctx, `
		SELECT gm.guild_id, gm.char_id, c.name, c.level, gm.rank, gm.joined_at
		FROM guild_members gm
		JOIN characters c ON c.id = gm.char_id
		WHERE gm.guild_id = $1
		ORDER BY gm.rank DESC, gm.joined_at ASC`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var m GuildMember
		var clvl int
		var rank int16
		if err := rows.Scan(&m.GuildID, &m.CharID, &m.Name, &clvl, &rank, &m.JoinedAt); err != nil {
			return nil, err
		}
		m.Level = uint16(clvl)
		m.Rank = uint8(rank)
		g.Members = append(g.Members, m)
	}

	return &g, rows.Err()
}

// LoadCharacterGuild loads the guild a character belongs to, or nil if none.
func LoadCharacterGuild(ctx context.Context, pool *pgxpool.Pool, charID int64) (*GuildData, error) {
	var guildID *int64
	err := pool.QueryRow(ctx, `SELECT guild_id FROM characters WHERE id = $1`, charID).Scan(&guildID)
	if errors.Is(err, pgx.ErrNoRows) || guildID == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return LoadGuild(ctx, pool, *guildID)
}
