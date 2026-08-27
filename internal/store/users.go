package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
)

func (s *Store) CreateUser(ctx context.Context, user domain.User) (domain.User, error) {
	now := user.CreatedAt.UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `INSERT INTO users(email, display_name, role, team_id, password_hash, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, user.Email, user.DisplayName, user.Role, user.TeamID, user.PasswordHash, user.Active, now, now)
	if err != nil {
		return domain.User{}, fmt.Errorf("create user: %w", classify(err))
	}
	user.ID, err = result.LastInsertId()
	if err != nil {
		return domain.User{}, fmt.Errorf("read user id: %w", err)
	}
	return user, nil
}

func (s *Store) FindUserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT id,email,display_name,role,team_id,password_hash,active,created_at FROM users WHERE email = ? COLLATE NOCASE`, email))
}

func (s *Store) FindUser(ctx context.Context, id int64) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT id,email,display_name,role,team_id,password_hash,active,created_at FROM users WHERE id = ?`, id))
}

func scanUser(row *sql.Row) (domain.User, error) {
	var user domain.User
	var teamID sql.NullInt64
	var created string
	if err := row.Scan(&user.ID, &user.Email, &user.DisplayName, &user.Role, &teamID, &user.PasswordHash, &user.Active, &created); err != nil {
		return domain.User{}, fmt.Errorf("scan user: %w", classify(err))
	}
	if teamID.Valid {
		user.TeamID = &teamID.Int64
	}
	var err error
	user.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return domain.User{}, fmt.Errorf("parse user creation time: %w", err)
	}
	return user, nil
}

func (s *Store) CreateSession(ctx context.Context, session domain.Session) (domain.Session, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO sessions(user_id,token_hash,expires_at,revoked_at,last_seen_at,created_at)
		VALUES(?,?,?,?,?,?)`, session.UserID, session.TokenHash, session.ExpiresAt.Format(time.RFC3339Nano), nil,
		session.CreatedAt.Format(time.RFC3339Nano), session.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return domain.Session{}, fmt.Errorf("create session: %w", classify(err))
	}
	session.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Session{}, fmt.Errorf("read session id: %w", err)
	}
	return session, nil
}

func (s *Store) ResolveSession(ctx context.Context, tokenHash string, now time.Time) (domain.Session, domain.User, error) {
	if session, user, ok := s.cachedSession(tokenHash, now); ok {
		return session, user, nil
	}
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.token_hash,s.expires_at,s.revoked_at,s.created_at,
		u.id,u.email,u.display_name,u.role,u.team_id,u.password_hash,u.active,u.created_at
		FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=?`, tokenHash)
	var session domain.Session
	var user domain.User
	var expires, created, userCreated string
	var revoked sql.NullString
	var teamID sql.NullInt64
	if err := row.Scan(&session.ID, &session.UserID, &session.TokenHash, &expires, &revoked, &created,
		&user.ID, &user.Email, &user.DisplayName, &user.Role, &teamID, &user.PasswordHash, &user.Active, &userCreated); err != nil {
		return domain.Session{}, domain.User{}, fmt.Errorf("resolve session: %w", classify(err))
	}
	var err error
	if session.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires); err != nil {
		return domain.Session{}, domain.User{}, fmt.Errorf("parse session expiry: %w", err)
	}
	if session.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return domain.Session{}, domain.User{}, fmt.Errorf("parse session creation: %w", err)
	}
	if revoked.Valid {
		stamp, err := time.Parse(time.RFC3339Nano, revoked.String)
		if err != nil {
			return domain.Session{}, domain.User{}, fmt.Errorf("parse session revocation: %w", err)
		}
		session.RevokedAt = &stamp
	}
	if teamID.Valid {
		user.TeamID = &teamID.Int64
	}
	user.CreatedAt, err = time.Parse(time.RFC3339Nano, userCreated)
	if err != nil {
		return domain.Session{}, domain.User{}, fmt.Errorf("parse user creation: %w", err)
	}
	if !user.Active {
		return domain.Session{}, domain.User{}, fmt.Errorf("inactive user: %w", domain.ErrUnauthorized)
	}
	if err := session.Usable(now); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at=? WHERE id=? AND revoked_at IS NULL`, now.UTC().Format(time.RFC3339Nano), session.ID)
	s.rememberSession(tokenHash, session, user)
	return session, user, nil
}

func (s *Store) cachedSession(tokenHash string, now time.Time) (domain.Session, domain.User, bool) {
	s.sessionCacheMu.RLock()
	entry, ok := s.hotSessions[tokenHash]
	s.sessionCacheMu.RUnlock()
	if !ok || !entry.user.Active || entry.session.Usable(now) != nil {
		return domain.Session{}, domain.User{}, false
	}
	return entry.session, entry.user, true
}

func (s *Store) rememberSession(tokenHash string, session domain.Session, user domain.User) {
	s.sessionCacheMu.Lock()
	defer s.sessionCacheMu.Unlock()
	s.sessionHits[tokenHash]++
	if s.sessionHits[tokenHash] >= 2 {
		s.hotSessions[tokenHash] = sessionCacheEntry{session: session, user: user}
	}
}

func (s *Store) RevokeSession(ctx context.Context, id int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, now.UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return fmt.Errorf("revoke session: %w", classify(err))
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count revoked session: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("session %d already revoked: %w", id, domain.ErrConflict)
	}
	return nil
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR (revoked_at IS NOT NULL AND revoked_at <= ?)`, now.UTC().Format(time.RFC3339Nano), now.Add(-24*time.Hour).UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", classify(err))
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count deleted sessions: %w", err)
	}
	return count, nil
}
