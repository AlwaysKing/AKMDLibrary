package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type SessionRepository struct {
	db *DB
}

func NewSessionRepository(db *DB) *SessionRepository {
	return &SessionRepository{db: db}
}

func (r *SessionRepository) Create(sessionID string, userID int, expiresAt time.Time) error {
	now := time.Now().Unix()
	if _, err := r.db.Exec(
		`DELETE FROM auth_sessions WHERE expires_at <= ? OR (revoked_at IS NOT NULL AND revoked_at <= ?)`,
		now,
		now-24*60*60,
	); err != nil {
		return fmt.Errorf("clean expired sessions: %w", err)
	}
	if _, err := r.db.Exec(
		`INSERT INTO auth_sessions (session_id, user_id, expires_at) VALUES (?, ?, ?)`,
		sessionID,
		userID,
		expiresAt.Unix(),
	); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (r *SessionRepository) IsActive(sessionID string, userID int, now time.Time) (bool, error) {
	var active int
	err := r.db.QueryRow(
		`SELECT 1
		 FROM auth_sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.session_id = ? AND s.user_id = ? AND s.revoked_at IS NULL AND s.expires_at > ?`,
		sessionID,
		userID,
		now.Unix(),
	).Scan(&active)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check session: %w", err)
	}
	return active == 1, nil
}

func (r *SessionRepository) Revoke(sessionID string) error {
	if _, err := r.db.Exec(
		`UPDATE auth_sessions SET revoked_at = ? WHERE session_id = ? AND revoked_at IS NULL`,
		time.Now().Unix(),
		sessionID,
	); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

func (r *SessionRepository) RevokeByUser(userID int) error {
	if _, err := r.db.Exec(
		`UPDATE auth_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
		time.Now().Unix(),
		userID,
	); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}
