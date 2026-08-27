package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/rescuebridge-core/internal/auth"
	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/store"
)

type BootstrapAccounts struct {
	CoordinatorEmail string
	CoordinatorPass  string
	FieldLeadEmail   string
	FieldLeadPass    string
	AuditorEmail     string
	AuditorPass      string
}

func Bootstrap(ctx context.Context, data *store.Store, now time.Time, accounts BootstrapAccounts) error {
	team, err := data.CreateTeam(ctx, domain.Team{Code: "NATIONAL-COMMS-1", Name: "国家应急通信一队", Region: "西南", Capabilities: []string{"satellite", "microwave", "fiber_repair"}, Active: true, Version: 1, CreatedAt: now, UpdatedAt: now})
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		return fmt.Errorf("bootstrap team: %w", err)
	}
	if errors.Is(err, domain.ErrConflict) {
		if err := data.DB().QueryRowContext(ctx, `SELECT id FROM teams WHERE code='NATIONAL-COMMS-1'`).Scan(&team.ID); err != nil {
			return fmt.Errorf("read bootstrap team: %w", err)
		}
	}
	users := []struct {
		email, name, password string
		role                  domain.Role
		teamID                *int64
	}{
		{accounts.CoordinatorEmail, "指挥协调员", accounts.CoordinatorPass, domain.RoleCoordinator, nil},
		{accounts.FieldLeadEmail, "现场队长", accounts.FieldLeadPass, domain.RoleFieldLead, &team.ID},
		{accounts.AuditorEmail, "审计观察员", accounts.AuditorPass, domain.RoleAuditor, nil},
	}
	for _, item := range users {
		if _, err := data.FindUserByEmail(ctx, item.email); err == nil {
			continue
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		hash, err := auth.HashPassword(item.password)
		if err != nil {
			return fmt.Errorf("hash bootstrap password: %w", err)
		}
		user := domain.User{Email: item.email, DisplayName: item.name, Role: item.role, TeamID: item.teamID, PasswordHash: hash, Active: true, CreatedAt: now}
		if _, err := data.CreateUser(ctx, user); err != nil {
			return fmt.Errorf("bootstrap user %s: %w", item.email, err)
		}
	}
	return nil
}
