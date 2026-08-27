package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/auth"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/testutil"
)

func TestUserAndSessionLifecycle(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	data := New(db)
	defer closeDB()
	now := testutil.Time()
	hash, err := auth.HashPassword("Coordinate!2026")
	if err != nil {
		t.Fatal(err)
	}
	user, err := data.CreateUser(context.Background(), domain.User{Email: "coord@example.test", DisplayName: "协调员", Role: domain.RoleCoordinator, PasswordHash: hash, Active: true, CreatedAt: now})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	found, err := data.FindUserByEmail(context.Background(), "COORD@example.test")
	if err != nil || found.ID != user.ID {
		t.Fatalf("find user: %+v %v", found, err)
	}
	plain, tokenHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	session, err := data.CreateSession(context.Background(), domain.Session{UserID: user.ID, TokenHash: tokenHash, ExpiresAt: now.Add(time.Hour), CreatedAt: now})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	resolved, resolvedUser, err := data.ResolveSession(context.Background(), auth.HashToken(plain), now.Add(10*time.Minute))
	if err != nil || resolved.ID != session.ID || resolvedUser.ID != user.ID {
		t.Fatalf("resolve: %+v %+v %v", resolved, resolvedUser, err)
	}
	if err := data.RevokeSession(context.Background(), session.ID, now.Add(20*time.Minute)); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, _, err := data.ResolveSession(context.Background(), tokenHash, now.Add(21*time.Minute)); !errors.Is(err, domain.ErrUnauthorized) && !errors.Is(err, domain.ErrExpired) {
		t.Fatalf("revoked session accepted: %v", err)
	}
}

func TestSessionExpiryAndCleanup(t *testing.T) {
	db, closeDB := testutil.NewDB(t)
	data := New(db)
	defer closeDB()
	now := testutil.Time()
	hash, _ := auth.HashPassword("Coordinate!2026")
	user, err := data.CreateUser(context.Background(), domain.User{Email: "expire@example.test", DisplayName: "过期测试", Role: domain.RoleCoordinator, PasswordHash: hash, Active: true, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	_, err = data.CreateSession(context.Background(), domain.Session{UserID: user.ID, TokenHash: "old-token", ExpiresAt: now.Add(-time.Hour), CreatedAt: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := data.DeleteExpiredSessions(context.Background(), now)
	if err != nil || deleted != 1 {
		t.Fatalf("cleanup: %d %v", deleted, err)
	}
}
