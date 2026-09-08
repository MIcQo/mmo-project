package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDuplicateUsername = errors.New("username already taken")
	ErrDuplicateCharName = errors.New("character name already taken")
	ErrNotFound          = errors.New("not found")
)

// pgUniqueViolation is the SQLSTATE for a unique index conflict. Letting the
// database arbitrate uniqueness -- rather than a SELECT-then-INSERT -- removes
// the race between two simultaneous registrations of the same name.
const pgUniqueViolation = "23505"

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

type Account struct {
	ID           int64
	Username     string
	PasswordHash string
	IsGM         bool
	IsBanned     bool
	BanReason    string
}

func CreateAccount(ctx context.Context, pool *pgxpool.Pool, username, passwordHash string) (int64, error) {
	var id int64
	err := pool.QueryRow(ctx,
		`INSERT INTO accounts (username, password_hash) VALUES ($1, $2) RETURNING id`,
		username, passwordHash).Scan(&id)
	if isUniqueViolation(err) {
		return 0, ErrDuplicateUsername
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

func FindAccountByUsername(ctx context.Context, pool *pgxpool.Pool, username string) (Account, error) {
	var a Account
	err := pool.QueryRow(ctx,
		`SELECT id, username, password_hash, is_gm, is_banned, ban_reason FROM accounts WHERE username = $1`,
		username).Scan(&a.ID, &a.Username, &a.PasswordHash, &a.IsGM, &a.IsBanned, &a.BanReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func SetAccountGM(ctx context.Context, pool *pgxpool.Pool, accountID int64, isGM bool) error {
	_, err := pool.Exec(ctx, `UPDATE accounts SET is_gm = $1 WHERE id = $2`, isGM, accountID)
	return err
}

func SetAccountBanned(ctx context.Context, pool *pgxpool.Pool, accountID int64, banned bool, reason string) error {
	_, err := pool.Exec(ctx, `UPDATE accounts SET is_banned = $1, ban_reason = $2 WHERE id = $3`, banned, reason, accountID)
	return err
}

func IsAccountBanned(ctx context.Context, pool *pgxpool.Pool, accountID int64) (bool, string, error) {
	var banned bool
	var reason string
	err := pool.QueryRow(ctx, `SELECT is_banned, ban_reason FROM accounts WHERE id = $1`, accountID).Scan(&banned, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", ErrNotFound
	}
	return banned, reason, err
}
