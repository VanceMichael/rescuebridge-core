package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/auth"
	"github.com/VanceMichael/rescuebridge-core/internal/clock"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type AuthService struct {
	store *store.Store
	clock clock.Clock
	ttl   time.Duration
}

type LoginResult struct {
	Token     string           `json:"token"`
	ExpiresAt time.Time        `json:"expires_at"`
	User      domain.Principal `json:"user"`
}

func NewAuthService(data *store.Store, businessClock clock.Clock, ttl time.Duration) *AuthService {
	return &AuthService{store: data, clock: businessClock, ttl: ttl}
}

func (s *AuthService) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || password == "" {
		return LoginResult{}, fmt.Errorf("credentials: %w", domain.ErrInvalid)
	}
	user, err := s.store.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, fmt.Errorf("credentials rejected: %w", domain.ErrUnauthorized)
		}
		return LoginResult{}, err
	}
	if !user.Active || auth.VerifyPassword(user.PasswordHash, password) != nil {
		return LoginResult{}, fmt.Errorf("credentials rejected: %w", domain.ErrUnauthorized)
	}
	plain, tokenHash, err := auth.NewToken()
	if err != nil {
		return LoginResult{}, err
	}
	now := s.clock.Now()
	session, err := s.store.CreateSession(ctx, domain.Session{UserID: user.ID, TokenHash: tokenHash, ExpiresAt: now.Add(s.ttl), CreatedAt: now})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: plain, ExpiresAt: session.ExpiresAt, User: domain.Principal{UserID: user.ID, Role: user.Role, TeamID: user.TeamID, Session: session.ID}}, nil
}

func (s *AuthService) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if len(token) < 32 || len(token) > 256 {
		return domain.Principal{}, fmt.Errorf("bearer token: %w", domain.ErrUnauthorized)
	}
	session, user, err := s.store.ResolveSession(ctx, auth.HashToken(token), s.clock.Now())
	if err != nil {
		if errors.Is(err, domain.ErrExpired) || errors.Is(err, domain.ErrNotFound) {
			return domain.Principal{}, fmt.Errorf("session unavailable: %w", domain.ErrUnauthorized)
		}
		return domain.Principal{}, err
	}
	return domain.Principal{UserID: user.ID, Role: user.Role, TeamID: user.TeamID, Session: session.ID}, nil
}

func (s *AuthService) Logout(ctx context.Context, principal domain.Principal) error {
	if principal.Session <= 0 || principal.UserID <= 0 {
		return fmt.Errorf("principal: %w", domain.ErrUnauthorized)
	}
	return s.store.RevokeSession(ctx, principal.Session, s.clock.Now())
}
