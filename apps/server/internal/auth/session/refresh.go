// Package session manages opaque server-side sessions and single-use rotating
// refresh tokens for human users signed in via GitHub OAuth.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RefreshManager handles single-use rotating refresh tokens.
type RefreshManager struct {
	Pool *pgxpool.Pool
	TTL  time.Duration
}

// ErrReuseDetected is returned when a token that was already used is presented again.
// Callers MUST treat this as an attack signal and revoke the full session chain.
var ErrReuseDetected = errors.New("refresh: reuse of spent token detected")

// ErrConcurrentRefresh is returned when a token spent within ReuseGrace is
// presented again: another tab sharing the cookie won the race. Nothing is
// revoked or issued; the caller should retry with its updated cookie.
var ErrConcurrentRefresh = errors.New("refresh: token already rotated by a concurrent request")

// ReuseGrace is how long after a rotation a replay of the spent token is
// treated as a benign concurrent refresh instead of reuse.
const ReuseGrace = 30 * time.Second

// Issue mints a new refresh token bound to the given session.
func (m *RefreshManager) Issue(ctx context.Context, sessionID uuid.UUID) (string, error) {
	tok, hash, err := newRefreshToken()
	if err != nil {
		return "", err
	}
	_, err = m.Pool.Exec(ctx,
		`INSERT INTO refresh_tokens (session_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
		sessionID, hash, time.Now().UTC().Add(m.TTL))
	if err != nil {
		return "", fmt.Errorf("insert refresh: %w", err)
	}
	return tok, nil
}

// RotateResult holds the newly minted session and refresh tokens returned by a
// single atomic Rotate transaction.
type RotateResult struct {
	SessionToken string
	RefreshToken string
	Session      Session
}

// Rotate atomically validates the presented refresh token and its parent
// session under a row lock, marks the presented token used, issues a
// replacement refresh token, and rotates the parent session's token_hash and
// expiry in place inside a single transaction.
//
// A spent token replayed within ReuseGrace (measured with the DB clock that
// wrote used_at) on a live session returns ErrConcurrentRefresh with no state
// change. Any other reuse revokes the parent session and expires unused
// refresh tokens inside the same transaction, commits, and returns
// ErrReuseDetected. If the parent session is already revoked or the
// token is missing/expired, Rotate returns ErrNotFound without mutating state.
func (m *RefreshManager) Rotate(
	ctx context.Context,
	presented string,
	sessionTTL time.Duration,
	ip, userAgent string,
) (RotateResult, error) {
	hash := hashRefresh(presented)
	tx, err := m.Pool.Begin(ctx)
	if err != nil {
		return RotateResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the parent sessions row BEFORE any refresh_tokens row so Rotate and
	// RevokeSessionByToken always acquire (sessions -> refresh_tokens) in the
	// same order and cannot deadlock against each other.
	var sessionID uuid.UUID
	err = tx.QueryRow(ctx,
		`SELECT session_id FROM refresh_tokens WHERE token_hash = $1 LIMIT 1`,
		hash,
	).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrNotFound
	}
	if err != nil {
		return RotateResult{}, err
	}

	var sessionRevokedAt *time.Time
	err = tx.QueryRow(ctx,
		`SELECT revoked_at FROM sessions WHERE id = $1 FOR UPDATE`,
		sessionID,
	).Scan(&sessionRevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrNotFound
	}
	if err != nil {
		return RotateResult{}, err
	}
	if sessionRevokedAt != nil {
		return RotateResult{}, ErrNotFound
	}

	var id uuid.UUID
	var usedAt *time.Time
	var expiresAt time.Time
	var inGrace bool
	err = tx.QueryRow(ctx, `
		SELECT id, used_at, expires_at,
		       COALESCE(used_at > clock_timestamp() - make_interval(secs => $3), false)
		FROM refresh_tokens
		WHERE token_hash = $1 AND session_id = $2
		LIMIT 1
		FOR UPDATE
	`, hash, sessionID, ReuseGrace.Seconds()).Scan(&id, &usedAt, &expiresAt, &inGrace)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateResult{}, ErrNotFound
	}
	if err != nil {
		return RotateResult{}, err
	}
	if usedAt != nil {
		if inGrace {
			return RotateResult{}, ErrConcurrentRefresh
		}
		if err := revokeSessionChainTx(ctx, tx, sessionID); err != nil {
			return RotateResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return RotateResult{}, err
		}
		return RotateResult{}, ErrReuseDetected
	}
	if time.Now().UTC().After(expiresAt) {
		return RotateResult{}, ErrNotFound
	}

	newRefreshTok, newRefreshHash, err := newRefreshToken()
	if err != nil {
		return RotateResult{}, err
	}
	newSessionTok, newSessionHash, err := newOpaqueToken()
	if err != nil {
		return RotateResult{}, err
	}

	now := time.Now().UTC()
	refExpires := now.Add(m.TTL)
	sessExpires := now.Add(sessionTTL)
	cleanIP := normalizeIP(ip)

	var newID uuid.UUID
	if err := tx.QueryRow(ctx,
		`INSERT INTO refresh_tokens (session_id, token_hash, expires_at) VALUES ($1,$2,$3) RETURNING id`,
		sessionID, newRefreshHash, refExpires).Scan(&newID); err != nil {
		return RotateResult{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE refresh_tokens SET used_at = clock_timestamp(), replaced_by = $2 WHERE id = $1`,
		id, newID); err != nil {
		return RotateResult{}, err
	}
	var sess Session
	if err := tx.QueryRow(ctx, `
		UPDATE sessions
		SET token_hash   = $2,
		    expires_at   = $3,
		    last_seen_at = now(),
		    ip           = NULLIF($4::text,'')::inet,
		    user_agent   = NULLIF($5::text,'')
		WHERE id = $1 AND revoked_at IS NULL
		RETURNING id, user_id, issued_at, expires_at, last_seen_at
	`, sessionID, newSessionHash, sessExpires, cleanIP, userAgent).
		Scan(&sess.ID, &sess.UserID, &sess.IssuedAt, &sess.ExpiresAt, &sess.LastSeenAt); err != nil {
		return RotateResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RotateResult{}, err
	}
	return RotateResult{
		SessionToken: newSessionTok,
		RefreshToken: newRefreshTok,
		Session:      sess,
	}, nil
}

// RevokeSessionByToken revokes the session associated with the presented
// refresh token and expires any unused refresh tokens for that session in a
// single transaction. Missing tokens are ignored without error.
func (m *RefreshManager) RevokeSessionByToken(ctx context.Context, presented string) error {
	if presented == "" {
		return nil
	}
	hash := hashRefresh(presented)
	tx, err := m.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var sessionID uuid.UUID
	err = tx.QueryRow(ctx,
		`SELECT session_id FROM refresh_tokens WHERE token_hash = $1 LIMIT 1`,
		hash,
	).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Lock sessions before updating refresh_tokens, matching Rotate's lock order.
	var revokedAt *time.Time
	err = tx.QueryRow(ctx,
		`SELECT revoked_at FROM sessions WHERE id = $1 FOR UPDATE`,
		sessionID,
	).Scan(&revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := revokeSessionChainTx(ctx, tx, sessionID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func revokeSessionChainTx(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID) error {
	if _, err := tx.Exec(ctx,
		`UPDATE sessions SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1`,
		sessionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE refresh_tokens SET expires_at = LEAST(expires_at, now()) WHERE session_id = $1 AND used_at IS NULL`,
		sessionID); err != nil {
		return err
	}
	return nil
}

func newRefreshToken() (string, string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	tok := hex.EncodeToString(buf)
	return tok, hashRefresh(tok), nil
}

func hashRefresh(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}
