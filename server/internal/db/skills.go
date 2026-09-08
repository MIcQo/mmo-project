package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNoSkillPoints = errors.New("insufficient skill points")
	ErrJobAlreadySet = errors.New("job already chosen")
)

type CharacterSkill struct {
	CharID     int64
	SkillVnum  int
	Level      int
	Mastery    int
	BooksRead  int
	LastReadAt *time.Time
}

// LoadCharacterSkills loads all learned skills for a character.
func LoadCharacterSkills(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]CharacterSkill, error) {
	rows, err := pool.Query(ctx, `
		SELECT char_id, skill_vnum, level, mastery, books_read, last_read_at
		FROM character_skills
		WHERE char_id = $1
		ORDER BY skill_vnum`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var skills []CharacterSkill
	for rows.Next() {
		var s CharacterSkill
		if err := rows.Scan(&s.CharID, &s.SkillVnum, &s.Level, &s.Mastery, &s.BooksRead, &s.LastReadAt); err != nil {
			return nil, err
		}
		skills = append(skills, s)
	}
	return skills, rows.Err()
}

// SaveCharacterSkill upserts a character's skill level, mastery, and books read.
func SaveCharacterSkill(ctx context.Context, pool *pgxpool.Pool, charID int64, skillVnum, level, mastery, booksRead int) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO character_skills (char_id, skill_vnum, level, mastery, books_read, last_read_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (char_id, skill_vnum)
		DO UPDATE SET level = EXCLUDED.level, mastery = EXCLUDED.mastery, books_read = EXCLUDED.books_read, last_read_at = EXCLUDED.last_read_at`,
		charID, skillVnum, level, mastery, booksRead)
	return err
}

// AllocSkillPoint deducts 1 skill point from character and increases skill level atomically.
func AllocSkillPoint(ctx context.Context, pool *pgxpool.Pool, charID int64, skillVnum int, newLevel, newMastery int) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var remainPoints int
	err = tx.QueryRow(ctx, `
		UPDATE characters SET skill_points = skill_points - 1, last_played = now()
		WHERE id = $1 AND skill_points > 0
		RETURNING skill_points`, charID).Scan(&remainPoints)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoSkillPoints
	}
	if err != nil {
		return 0, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO character_skills (char_id, skill_vnum, level, mastery)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (char_id, skill_vnum)
		DO UPDATE SET level = EXCLUDED.level, mastery = EXCLUDED.mastery`,
		charID, skillVnum, newLevel, newMastery)
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return remainPoints, nil
}

// SetCharacterJob sets a character's specialization tree and initializes its skills.
func SetCharacterJob(ctx context.Context, pool *pgxpool.Pool, charID int64, job int, initialSkillVnums []int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE characters SET job = $2, last_played = now()
		WHERE id = $1 AND (job = 0 OR job = $2)`, charID, job)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrJobAlreadySet
	}

	for _, vnum := range initialSkillVnums {
		_, err = tx.Exec(ctx, `
			INSERT INTO character_skills (char_id, skill_vnum, level, mastery)
			VALUES ($1, $2, 0, 0)
			ON CONFLICT (char_id, skill_vnum) DO NOTHING`, charID, vnum)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}
