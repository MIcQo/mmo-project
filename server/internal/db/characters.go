package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxCharactersPerAccount caps the character list so CharList always fits a frame.
const MaxCharactersPerAccount = 4

type Character struct {
	ID         int64
	AccountID  int64
	Name       string
	MapID      int
	X, Y       float32
	Level      int
	HP, MaxHP  int
	Exp        int64
	Appearance int
}

func ListCharacters(ctx context.Context, pool *pgxpool.Pool, accountID int64) ([]Character, error) {
	rows, err := pool.Query(ctx, `
		SELECT id, account_id, name, map_id, x, y, level, hp, max_hp, exp, appearance
		FROM characters WHERE account_id = $1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Character
	for rows.Next() {
		var c Character
		if err := rows.Scan(&c.ID, &c.AccountID, &c.Name, &c.MapID, &c.X, &c.Y,
			&c.Level, &c.HP, &c.MaxHP, &c.Exp, &c.Appearance); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func CreateCharacter(ctx context.Context, pool *pgxpool.Pool, accountID int64, name string,
	mapID int, x, y float32, maxHP, appearance int) (Character, error) {

	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM characters WHERE account_id = $1`, accountID).Scan(&count); err != nil {
		return Character{}, err
	}
	if count >= MaxCharactersPerAccount {
		return Character{}, errors.New("character slots are full")
	}

	c := Character{
		AccountID: accountID, Name: name, MapID: mapID,
		X: x, Y: y, Level: 1, HP: maxHP, MaxHP: maxHP, Appearance: appearance,
	}
	err := pool.QueryRow(ctx, `
		INSERT INTO characters (account_id, name, map_id, x, y, level, hp, max_hp, appearance)
		VALUES ($1, $2, $3, $4, $5, 1, $6, $6, $7) RETURNING id`,
		accountID, name, mapID, x, y, maxHP, appearance).Scan(&c.ID)
	if isUniqueViolation(err) {
		return Character{}, ErrDuplicateCharName
	}
	if err != nil {
		return Character{}, err
	}
	return c, nil
}

// LoadCharacter fetches one character, verifying it belongs to the account.
// The ownership check lives in the WHERE clause so a forged char_id cannot
// select someone else's character.
func LoadCharacter(ctx context.Context, pool *pgxpool.Pool, accountID, charID int64) (Character, error) {
	var c Character
	err := pool.QueryRow(ctx, `
		SELECT id, account_id, name, map_id, x, y, level, hp, max_hp, exp, appearance
		FROM characters WHERE id = $1 AND account_id = $2`, charID, accountID).
		Scan(&c.ID, &c.AccountID, &c.Name, &c.MapID, &c.X, &c.Y, &c.Level, &c.HP, &c.MaxHP, &c.Exp, &c.Appearance)
	if errors.Is(err, pgx.ErrNoRows) {
		return Character{}, ErrNotFound
	}
	return c, err
}

// SaveCharacterState checkpoints position and HP. This is the one write path
// that is allowed to be lossy: losing the last few seconds of walking is
// acceptable, losing item ownership is not.
func SaveCharacterState(ctx context.Context, pool *pgxpool.Pool, charID int64, x, y float32, hp int) error {
	_, err := pool.Exec(ctx, `
		UPDATE characters SET x = $2, y = $3, hp = $4, last_played = now()
		WHERE id = $1`, charID, x, y, hp)
	return err
}
