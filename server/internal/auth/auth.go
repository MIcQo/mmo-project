// Package auth handles credential hashing and session tokens.
//
// Passwords are bcrypt-hashed and only ever stored in Postgres. Session tokens
// live in Redis and are disposable: losing Redis costs every player a re-login
// and nothing more.
package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	MinPasswordLen = 6
	MaxPasswordLen = 72 // bcrypt silently truncates beyond 72 bytes

	bcryptCost = bcrypt.DefaultCost
)

var (
	usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,20}$`)
	charNamePattern = regexp.MustCompile(`^[a-zA-Z0-9]{2,16}$`)

	ErrBadCredentials = errors.New("invalid username or password")
)

func ValidateUsername(u string) error {
	if !usernamePattern.MatchString(u) {
		return errors.New("username must be 3-20 characters of letters, digits or underscore")
	}
	return nil
}

func ValidatePassword(p string) error {
	if utf8.RuneCountInString(p) < MinPasswordLen {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLen)
	}
	if len(p) > MaxPasswordLen {
		return fmt.Errorf("password must be at most %d bytes", MaxPasswordLen)
	}
	return nil
}

func ValidateCharacterName(n string) error {
	if !charNamePattern.MatchString(n) {
		return errors.New("character name must be 2-16 letters or digits")
	}
	return nil
}

func HashPassword(plain string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// VerifyPassword reports whether plain matches the stored hash. It returns
// ErrBadCredentials for a mismatch so callers cannot accidentally leak which
// half of the credential pair was wrong.
func VerifyPassword(hash, plain string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)); err != nil {
		return ErrBadCredentials
	}
	return nil
}

// NewSessionToken returns 256 bits of cryptographic randomness.
func NewSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
