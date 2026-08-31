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
		`SELECT id, username, password_hash FROM accounts WHERE username = $1`,
		username).Scan(&a.ID, &a.Username, &a.PasswordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}
