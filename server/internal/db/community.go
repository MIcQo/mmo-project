package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	MaxFriends = 100
	MaxBlocks  = 50
)

var (
	ErrFriendsLimitExceeded = errors.New("maximum 100 friends reached")
	ErrBlocksLimitExceeded  = errors.New("maximum 50 blocked players reached")
)

// GetFriends returns the list of friend character names for the given character.
func GetFriends(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]string, error) {
	rows, err := pool.Query(ctx, `
		SELECT friend_name FROM character_friends
		WHERE char_id = $1
		ORDER BY friend_name`, charID)
	if err != nil {
		return nil, fmt.Errorf("query friends: %w", err)
	}
	defer rows.Close()

	var friends []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan friend: %w", err)
		}
		friends = append(friends, name)
	}
	return friends, rows.Err()
}

// AddFriend inserts a friend for the given character, enforcing the 100 friend limit.
func AddFriend(ctx context.Context, pool *pgxpool.Pool, charID int64, friendName string) error {
	var count int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM character_friends WHERE char_id = $1`, charID).Scan(&count)
	if err != nil {
		return fmt.Errorf("count friends: %w", err)
	}
	if count >= MaxFriends {
		return ErrFriendsLimitExceeded
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO character_friends (char_id, friend_name)
		VALUES ($1, $2)
		ON CONFLICT (char_id, friend_name) DO NOTHING`, charID, friendName)
	if err != nil {
		return fmt.Errorf("insert friend: %w", err)
	}
	return nil
}

// RemoveFriend removes a friend for the given character.
func RemoveFriend(ctx context.Context, pool *pgxpool.Pool, charID int64, friendName string) error {
	_, err := pool.Exec(ctx, `
		DELETE FROM character_friends
		WHERE char_id = $1 AND friend_name = $2`, charID, friendName)
	if err != nil {
		return fmt.Errorf("delete friend: %w", err)
	}
	return nil
}

// GetBlocks returns the list of blocked character names for the given character.
func GetBlocks(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]string, error) {
	rows, err := pool.Query(ctx, `
		SELECT blocked_name FROM character_blocks
		WHERE char_id = $1
		ORDER BY blocked_name`, charID)
	if err != nil {
		return nil, fmt.Errorf("query blocks: %w", err)
	}
	defer rows.Close()

	var blocks []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		blocks = append(blocks, name)
	}
	return blocks, rows.Err()
}

// AddBlock inserts a blocked player, enforcing the 50 block limit.
func AddBlock(ctx context.Context, pool *pgxpool.Pool, charID int64, blockedName string) error {
	var count int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM character_blocks WHERE char_id = $1`, charID).Scan(&count)
	if err != nil {
		return fmt.Errorf("count blocks: %w", err)
	}
	if count >= MaxBlocks {
		return ErrBlocksLimitExceeded
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO character_blocks (char_id, blocked_name)
		VALUES ($1, $2)
		ON CONFLICT (char_id, blocked_name) DO NOTHING`, charID, blockedName)
	if err != nil {
		return fmt.Errorf("insert block: %w", err)
	}
	return nil
}

// RemoveBlock removes a blocked player.
func RemoveBlock(ctx context.Context, pool *pgxpool.Pool, charID int64, blockedName string) error {
	_, err := pool.Exec(ctx, `
		DELETE FROM character_blocks
		WHERE char_id = $1 AND blocked_name = $2`, charID, blockedName)
	if err != nil {
		return fmt.Errorf("delete block: %w", err)
	}
	return nil
}
