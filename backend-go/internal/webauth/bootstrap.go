package webauth

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
)

func BootstrapAdmin(ctx context.Context, envCfg *config.EnvConfig, db database.DB) error {
	return NewService(NewStore(db)).BootstrapAdmin(ctx, envCfg, db)
}

func (s *Service) BootstrapAdmin(ctx context.Context, envCfg *config.EnvConfig, db database.DB) error {
	if envCfg == nil {
		return fmt.Errorf("bootstrap admin: env config is required")
	}
	if db == nil {
		db = s.store.db
	}

	username := strings.TrimSpace(envCfg.AdminUsername)
	if envCfg.AdminReset {
		admin, err := s.bootstrapResetAdmin(ctx, username, envCfg.AdminPassword)
		if err != nil {
			return err
		}
		return backfillAPIKeyOwners(ctx, db, admin.ID)
	}

	activeAdmins, err := s.store.CountActiveAdmins(ctx)
	if err != nil {
		return err
	}

	var admin *User
	if activeAdmins == 0 {
		if username == "" {
			return ErrAdminUsernameMissing
		}
		if envCfg.AdminPassword == "" {
			return ErrBootstrapPassword
		}
		admin, err = s.createOrResetBootstrapAdmin(ctx, username, envCfg.AdminPassword)
		if err != nil {
			return err
		}
	} else {
		admin, err = s.bootstrapOwner(ctx, username)
		if err != nil {
			return err
		}
	}

	return backfillAPIKeyOwners(ctx, db, admin.ID)
}

func (s *Service) bootstrapResetAdmin(ctx context.Context, username, password string) (*User, error) {
	if username == "" {
		return nil, ErrAdminUsernameMissing
	}
	if password == "" {
		return nil, ErrBootstrapPassword
	}

	log.Printf("CC_BRIDGE_ADMIN_RESET=true; resetting portal admin %q and revoking sessions", username)
	return s.createOrResetBootstrapAdmin(ctx, username, password)
}

func (s *Service) createOrResetBootstrapAdmin(ctx context.Context, username, password string) (*User, error) {
	if config.IsPlaceholderAdminPassword(password) {
		return nil, ErrSampleAdminPassword
	}
	user, err := s.store.GetUserByUsername(ctx, username)
	if err != nil && err != ErrNotFound {
		return nil, err
	}
	if err == ErrNotFound {
		return s.CreateUser(ctx, username, password, RoleAdmin)
	}

	if user.Role != RoleAdmin {
		if err := s.store.SetUserRole(ctx, user.ID, RoleAdmin); err != nil {
			return nil, err
		}
	}
	if user.Status != UserStatusActive {
		if err := s.store.SetUserStatus(ctx, user.ID, UserStatusActive); err != nil {
			return nil, err
		}
	}
	if err := s.ResetPassword(ctx, user.ID, password); err != nil {
		return nil, err
	}
	return s.store.GetUserByID(ctx, user.ID)
}

func (s *Service) bootstrapOwner(ctx context.Context, username string) (*User, error) {
	if username != "" {
		user, err := s.store.GetUserByUsername(ctx, username)
		if err == nil && user.Role == RoleAdmin && user.Status == UserStatusActive {
			return user, nil
		}
		if err != nil && err != ErrNotFound {
			return nil, err
		}
	}

	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range users {
		if users[i].Role == RoleAdmin && users[i].Status == UserStatusActive {
			return &users[i], nil
		}
	}
	return nil, ErrBootstrapPassword
}

func backfillAPIKeyOwners(ctx context.Context, db database.DB, ownerUserID string) error {
	_, err := db.ExecContext(ctx, `
		UPDATE api_keys
		SET owner_user_id = ?
		WHERE owner_user_id IS NULL`, ownerUserID)
	if err != nil {
		return fmt.Errorf("backfill api key owners: %w", err)
	}
	return nil
}
