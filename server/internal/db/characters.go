package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxCharactersPerAccount caps the character list so CharList always fits a frame.
const MaxCharactersPerAccount = 4

// Character is one row of characters. Level, Exp and the four status points
// are progression state; MaxHP and MaxSP are the derived maxima cached on the
// row so the character list can show them without recomputing.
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

	ST, HT, DX, IQ int
	StatusPoints   int
	SP, MaxSP      int
	// ProgressVersion guards SaveCharacterProgress: a write applies only when
	// it carries a newer version than the row holds.
	ProgressVersion int64
	Gold            int64
	Job             int
	SkillPoints     int
	Empire          int
	Alignment       int
	PKMode          int
}

const characterColumns = `id, account_id, name, map_id, x, y, level, hp, max_hp, exp, appearance,
	st, ht, dx, iq, status_points, sp, max_sp, progress_version, gold, job, skill_points,
	empire, alignment, pk_mode`

func scanCharacter(row pgx.Row) (Character, error) {
	var c Character
	err := row.Scan(&c.ID, &c.AccountID, &c.Name, &c.MapID, &c.X, &c.Y,
		&c.Level, &c.HP, &c.MaxHP, &c.Exp, &c.Appearance,
		&c.ST, &c.HT, &c.DX, &c.IQ, &c.StatusPoints, &c.SP, &c.MaxSP, &c.ProgressVersion, &c.Gold,
		&c.Job, &c.SkillPoints, &c.Empire, &c.Alignment, &c.PKMode)
	return c, err
}

func ListCharacters(ctx context.Context, pool *pgxpool.Pool, accountID int64) ([]Character, error) {
	rows, err := pool.Query(ctx, `
		SELECT `+characterColumns+`
		FROM characters WHERE account_id = $1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Character
	for rows.Next() {
		c, err := scanCharacter(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// NewCharacter is what a creation needs from the caller. Level 1, exp 0, full
// HP and SP, no spent points and progress_version 0 are fixed here rather than
// passed in, because there is exactly one valid shape for a fresh character.
type NewCharacter struct {
	AccountID  int64
	Name       string
	MapID      int
	X, Y       float32
	Appearance int
	Empire     int

	ST, HT, DX, IQ int
	MaxHP, MaxSP   int
}

func CreateCharacter(ctx context.Context, pool *pgxpool.Pool, nc NewCharacter) (Character, error) {
	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM characters WHERE account_id = $1`, nc.AccountID).Scan(&count); err != nil {
		return Character{}, err
	}
	if count >= MaxCharactersPerAccount {
		return Character{}, errors.New("character slots are full")
	}

	emp := nc.Empire
	if emp <= 0 {
		emp = 1 // default to Shinsoo
	}

	c := Character{
		AccountID: nc.AccountID, Name: nc.Name, MapID: nc.MapID,
		X: nc.X, Y: nc.Y, Level: 1, HP: nc.MaxHP, MaxHP: nc.MaxHP, Appearance: nc.Appearance,
		ST: nc.ST, HT: nc.HT, DX: nc.DX, IQ: nc.IQ, SP: nc.MaxSP, MaxSP: nc.MaxSP,
		Empire: emp, Alignment: 0, PKMode: 0,
	}
	err := pool.QueryRow(ctx, `
		INSERT INTO characters (account_id, name, map_id, x, y, level, hp, max_hp, appearance,
			st, ht, dx, iq, status_points, sp, max_sp, empire, alignment, pk_mode)
		VALUES ($1, $2, $3, $4, $5, 1, $6, $6, $7, $8, $9, $10, $11, 0, $12, $12, $13, 0, 0) RETURNING id`,
		nc.AccountID, nc.Name, nc.MapID, nc.X, nc.Y, nc.MaxHP, nc.Appearance,
		nc.ST, nc.HT, nc.DX, nc.IQ, nc.MaxSP, emp).Scan(&c.ID)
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
	c, err := scanCharacter(pool.QueryRow(ctx, `
		SELECT `+characterColumns+`
		FROM characters WHERE id = $1 AND account_id = $2`, charID, accountID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Character{}, ErrNotFound
	}
	return c, err
}

// CharacterState is the lossy checkpoint: position, vitals and within-level
// exp. Level is carried as a guard only and never written.
type CharacterState struct {
	CharID int64
	X, Y   float32
	HP, SP int
	Level  int
	Exp    int64
}

// SaveCharacterState checkpoints position and vitals. This is the write path
// that is allowed to be lossy: losing the last few seconds of walking is
// acceptable, losing a level is not -- so this never writes level, and every
// other field is guarded on the level the zone believed the character had.
// A checkpoint queued before a level-up and applied after it therefore
// changes nothing but position: it cannot write the pre-level-up HP over the
// full heal the progress write committed, and exp can only ever grow within a
// level, so a stale value never wins.
func SaveCharacterState(ctx context.Context, pool *pgxpool.Pool, s CharacterState) error {
	_, err := pool.Exec(ctx, `
		UPDATE characters SET
			x = $2, y = $3,
			hp  = CASE WHEN level = $6 THEN $4 ELSE hp END,
			sp  = CASE WHEN level = $6 THEN $5 ELSE sp END,
			exp = CASE WHEN level = $6 THEN GREATEST(exp, $7) ELSE exp END,
			last_played = now()
		WHERE id = $1`, s.CharID, s.X, s.Y, s.HP, s.SP, s.Level, s.Exp)
	return err
}

// CharacterProgress is the full progression snapshot: everything a level-up or
// a stat allocation changes, plus position so a logout needs one write.
type CharacterProgress struct {
	CharID  int64
	Version int64
	// MapID travels with the position because a warp changes both at once. A
	// snapshot that wrote the new coordinates against the old map would put the
	// character at highland coordinates on the starter field after a crash --
	// the two are one fact, not two.
	MapID int
	X, Y  float32
	Level int
	Exp   int64

	ST, HT, DX, IQ int
	StatusPoints   int
	MaxHP, MaxSP   int
	HP, SP         int
	Gold           int64
	Job            int
	SkillPoints    int
	Alignment      int
	PKMode         int
}

// SaveCharacterProgress writes the snapshot if, and only if, its version is
// newer than the row's. The critical worker pool runs several jobs at once, so
// a level-up followed a moment later by an allocation can reach Postgres in
// either order; the version makes the older one a no-op instead of a
// regression. It reports whether the row accepted the write and the version
// the row holds afterwards -- a refusal is the expected outcome for a
// superseded snapshot, not an error, and the row's version is what a caller
// that was not superseded but merely behind (a relog that loaded the row
// before the previous session's last write landed) needs to climb past.
//
// exp keeps the larger value when the level is unchanged: an allocation's
// snapshot can carry an exp older than a lossy checkpoint that already landed.
// The CASE reads the pre-update level, which is the comparison that matters.
func SaveCharacterProgress(ctx context.Context, pool *pgxpool.Pool, p CharacterProgress) (applied bool, rowVersion int64, err error) {
	tag, err := pool.Exec(ctx, `
		UPDATE characters SET
			map_id = $16,
			x = $3, y = $4,
			level = $5,
			exp = CASE WHEN level = $5 THEN GREATEST(exp, $6) ELSE $6 END,
			st = $7, ht = $8, dx = $9, iq = $10, status_points = $11,
			max_hp = $12, max_sp = $13, hp = $14, sp = $15,
			gold = $17,
			job = $18,
			skill_points = $19,
			alignment = $20,
			pk_mode = $21,
			progress_version = $2,
			last_played = now()
		WHERE id = $1 AND progress_version < $2`,
		p.CharID, p.Version, p.X, p.Y, p.Level, p.Exp,
		p.ST, p.HT, p.DX, p.IQ, p.StatusPoints,
		p.MaxHP, p.MaxSP, p.HP, p.SP, p.MapID, p.Gold,
		p.Job, p.SkillPoints, p.Alignment, p.PKMode)
	if err != nil {
		return false, 0, err
	}
	if tag.RowsAffected() == 1 {
		return true, p.Version, nil
	}
	var current int64
	if err := pool.QueryRow(ctx,
		`SELECT progress_version FROM characters WHERE id = $1`, p.CharID).Scan(&current); err != nil {
		return false, 0, err
	}
	return false, current, nil
}

// UpdateCharacterGold credits or debits gold from a character atomically.
// It returns an error if a debit would take gold below zero.
func UpdateCharacterGold(ctx context.Context, pool *pgxpool.Pool, charID int64, delta int64) (int64, error) {
	var newGold int64
	err := pool.QueryRow(ctx, `
		UPDATE characters
		SET gold = gold + $2, last_played = now()
		WHERE id = $1 AND gold + $2 >= 0
		RETURNING gold`, charID, delta).Scan(&newGold)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errors.New("insufficient gold")
	}
	return newGold, err
}

// GetCharacterByName fetches a character row by case-insensitive name.
func GetCharacterByName(ctx context.Context, pool *pgxpool.Pool, name string) (Character, error) {
	c, err := scanCharacter(pool.QueryRow(ctx, `
		SELECT `+characterColumns+`
		FROM characters WHERE lower(name) = lower($1)`, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return Character{}, ErrNotFound
	}
	return c, err
}
