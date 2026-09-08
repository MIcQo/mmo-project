package db

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	HorseLevel      int
	HorseRiding     bool
	IsGM            bool
}

const characterColumns = `id, account_id, name, map_id, x, y, level, hp, max_hp, exp, appearance,
	st, ht, dx, iq, status_points, sp, max_sp, progress_version, gold, job, skill_points,
	empire, alignment, pk_mode, horse_level, horse_riding, is_gm`

func scanCharacter(row pgx.Row) (Character, error) {
	var c Character
	err := row.Scan(&c.ID, &c.AccountID, &c.Name, &c.MapID, &c.X, &c.Y,
		&c.Level, &c.HP, &c.MaxHP, &c.Exp, &c.Appearance,
		&c.ST, &c.HT, &c.DX, &c.IQ, &c.StatusPoints, &c.SP, &c.MaxSP, &c.ProgressVersion, &c.Gold,
		&c.Job, &c.SkillPoints, &c.Empire, &c.Alignment, &c.PKMode, &c.HorseLevel, &c.HorseRiding, &c.IsGM)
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
	MapID              int
	X, Y               float32
	Level              int
	Exp                int64
	AllowExpRegression bool

	ST, HT, DX, IQ int
	StatusPoints   int
	MaxHP, MaxSP   int
	HP, SP         int
	Gold           int64
	Job            int
	SkillPoints    int
	Alignment      int
	PKMode         int
	HorseLevel     int
	HorseRiding    bool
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
	expClause := "CASE WHEN level = $5 THEN GREATEST(exp, $6) ELSE $6 END"
	if p.AllowExpRegression {
		expClause = "$6"
	}
	query := fmt.Sprintf(`
		UPDATE characters SET
			map_id = $16,
			x = $3, y = $4,
			level = $5,
			exp = %s,
			st = $7, ht = $8, dx = $9, iq = $10, status_points = $11,
			max_hp = $12, max_sp = $13, hp = $14, sp = $15,
			gold = $17,
			job = $18,
			skill_points = $19,
			alignment = $20,
			pk_mode = $21,
			horse_level = $22,
			horse_riding = $23,
			progress_version = $2,
			last_played = now()
		WHERE id = $1 AND progress_version < $2`, expClause)
	tag, err := pool.Exec(ctx, query,
		p.CharID, p.Version, p.X, p.Y, p.Level, p.Exp,
		p.ST, p.HT, p.DX, p.IQ, p.StatusPoints,
		p.MaxHP, p.MaxSP, p.HP, p.SP, p.MapID, p.Gold,
		p.Job, p.SkillPoints, p.Alignment, p.PKMode, p.HorseLevel, p.HorseRiding)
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

type CharacterQuest struct {
	CharID    int64
	QuestID   int
	State     int
	Progress  int
	UpdatedAt time.Time
}

func LoadCharacterQuests(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]CharacterQuest, error) {
	rows, err := pool.Query(ctx, `
		SELECT char_id, quest_id, state, progress, updated_at
		FROM character_quests
		WHERE char_id = $1 ORDER BY quest_id`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CharacterQuest
	for rows.Next() {
		var q CharacterQuest
		if err := rows.Scan(&q.CharID, &q.QuestID, &q.State, &q.Progress, &q.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func SaveCharacterQuest(ctx context.Context, pool *pgxpool.Pool, charID int64, questID, state, progress int) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO character_quests (char_id, quest_id, state, progress, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (char_id, quest_id)
		DO UPDATE SET state = $3, progress = $4, updated_at = now()`,
		charID, questID, state, progress)
	return err
}

func SetCharacterHorseLevel(ctx context.Context, pool *pgxpool.Pool, charID int64, level int) error {
	_, err := pool.Exec(ctx, `
		UPDATE characters SET horse_level = $2, last_played = now()
		WHERE id = $1`, charID, level)
	return err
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

// CompleteQuest commits quest completion, consumes required items, awards gold, horse level,
// and reward items in a single atomic database transaction.
func CompleteQuest(ctx context.Context, pool *pgxpool.Pool, charID int64, questID int,
	consumeVnum, consumeCount int,
	rewardGold int64,
	rewardHorseLevel int,
	rewardItemVnum, rewardItemCount, targetSlot int,
) (rewardItem *InventoryItem, newGold int64, newHorseLevel int, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	defer tx.Rollback(ctx)

	// 1. Mark quest completed
	_, err = tx.Exec(ctx, `
		INSERT INTO character_quests (char_id, quest_id, state, progress, updated_at)
		VALUES ($1, $2, 2, 0, now())
		ON CONFLICT (char_id, quest_id)
		DO UPDATE SET state = 2, updated_at = now()`,
		charID, questID)
	if err != nil {
		return nil, 0, 0, err
	}

	// 2. Consume items if required
	if consumeVnum > 0 && consumeCount > 0 {
		rows, err := tx.Query(ctx, `
			SELECT id, count FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND vnum = $2
			ORDER BY slot ASC FOR UPDATE`,
			charID, consumeVnum)
		if err != nil {
			return nil, 0, 0, err
		}
		type itemRow struct {
			id    int64
			count int
		}
		var items []itemRow
		totalAvailable := 0
		for rows.Next() {
			var ir itemRow
			if err := rows.Scan(&ir.id, &ir.count); err != nil {
				rows.Close()
				return nil, 0, 0, err
			}
			items = append(items, ir)
			totalAvailable += ir.count
		}
		rows.Close()

		if totalAvailable < consumeCount {
			return nil, 0, 0, ErrInsufficient
		}

		remaining := consumeCount
		for _, ir := range items {
			if remaining <= 0 {
				break
			}
			if ir.count <= remaining {
				_, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, ir.id)
				if err != nil {
					return nil, 0, 0, err
				}
				remaining -= ir.count
			} else {
				_, err := tx.Exec(ctx, `UPDATE item_instances SET count = count - $2 WHERE id = $1`, ir.id, remaining)
				if err != nil {
					return nil, 0, 0, err
				}
				remaining = 0
			}
		}
	}

	// 3. Award gold
	if rewardGold > 0 {
		err = tx.QueryRow(ctx, `
			UPDATE characters SET gold = gold + $2, last_played = now()
			WHERE id = $1 RETURNING gold`, charID, rewardGold).Scan(&newGold)
		if err != nil {
			return nil, 0, 0, err
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1`, charID).Scan(&newGold)
		if err != nil {
			return nil, 0, 0, err
		}
	}

	// 4. Award horse level
	if rewardHorseLevel > 0 {
		err = tx.QueryRow(ctx, `
			UPDATE characters SET horse_level = GREATEST(horse_level, $2), last_played = now()
			WHERE id = $1 RETURNING horse_level`, charID, rewardHorseLevel).Scan(&newHorseLevel)
		if err != nil {
			return nil, 0, 0, err
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT horse_level FROM characters WHERE id = $1`, charID).Scan(&newHorseLevel)
		if err != nil {
			return nil, 0, 0, err
		}
	}

	// 5. Award item if specified
	if rewardItemVnum > 0 && rewardItemCount > 0 {
		row := tx.QueryRow(ctx, `
			INSERT INTO item_instances (owner_char_id, "window", slot, vnum, count)
			VALUES ($1, 0, $2, $3, $4)
			RETURNING `+itemInstanceColumns,
			charID, targetSlot, rewardItemVnum, rewardItemCount)
		it, err := scanInventoryItem(row)
		if err != nil {
			return nil, 0, 0, err
		}
		rewardItem = &it
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, 0, err
	}
	return rewardItem, newGold, newHorseLevel, nil
}

// SetCharacterGM updates the is_gm flag for a character.
func SetCharacterGM(ctx context.Context, pool *pgxpool.Pool, charID int64, isGM bool) error {
	_, err := pool.Exec(ctx, `UPDATE characters SET is_gm = $1 WHERE id = $2`, isGM, charID)
	return err
}
