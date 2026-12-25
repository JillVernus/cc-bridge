package webauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	defaultSessionTTL = 7 * 24 * time.Hour
	maxCSRFHashes     = 5
	minPasswordLength = 12
	dummyPassword     = "cc-bridge-dummy-password"
)

var dummyPasswordHash = []byte("$2a$10$OYNqXW4rJiWdecR2WUDic.vWTvLwEf.cvX.Ht.ixzM92zhTIY0G.W")

type Service struct {
	store *Store
}

func NewService(store *Store) *Service {
	return &Service{store: store}
}

func (s *Service) Login(ctx context.Context, username, password string) (sessionToken, csrfToken string, user *User, err error) {
	user, err = s.store.GetUserByUsername(ctx, username)
	if err != nil {
		if err == ErrNotFound {
			_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
			return "", "", nil, ErrInvalidCredentials
		}
		return "", "", nil, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return "", "", nil, ErrInvalidCredentials
	}
	if user.Status != UserStatusActive {
		return "", "", nil, ErrInvalidCredentials
	}

	sessionToken, err = generateToken()
	if err != nil {
		return "", "", nil, err
	}
	csrfToken, err = generateToken()
	if err != nil {
		return "", "", nil, err
	}

	if _, err := s.store.CreateSession(ctx, user.ID, user.PasswordHash, hashToken(sessionToken), hashToken(csrfToken), time.Now().UTC().Add(defaultSessionTTL)); err != nil {
		return "", "", nil, err
	}
	if err := s.store.setLastLoginAt(ctx, user.ID, time.Now().UTC()); err != nil {
		return "", "", nil, err
	}

	return sessionToken, csrfToken, user, nil
}

func (s *Service) AuthenticateSession(ctx context.Context, sessionToken string) (*User, *Session, error) {
	session, user, err := s.store.GetSessionByTokenHash(ctx, hashToken(sessionToken))
	if err != nil {
		if err == ErrNotFound {
			return nil, nil, ErrInvalidSession
		}
		return nil, nil, err
	}
	if user.Status != UserStatusActive {
		_ = s.store.DeleteSession(ctx, session.ID)
		return nil, nil, ErrDisabledUser
	}
	if err := s.store.TouchSession(ctx, session.ID); err != nil {
		if err == ErrNotFound {
			return nil, nil, ErrInvalidSession
		}
		return nil, nil, err
	}
	return user, session, nil
}

func (s *Service) IssueCSRFToken(ctx context.Context, sessionID string) (csrfToken string, err error) {
	_, user, err := s.store.GetSessionByID(ctx, sessionID)
	if err != nil {
		if err == ErrNotFound {
			return "", ErrInvalidSession
		}
		return "", err
	}
	if user.Status != UserStatusActive {
		_ = s.store.DeleteSession(ctx, sessionID)
		return "", ErrDisabledUser
	}

	csrfToken, err = generateToken()
	if err != nil {
		return "", err
	}
	if err := s.store.AddSessionCSRFHash(ctx, sessionID, hashToken(csrfToken), maxCSRFHashes); err != nil {
		if err == ErrNotFound {
			return "", ErrInvalidSession
		}
		return "", err
	}
	return csrfToken, nil
}

func (s *Service) ValidateCSRFToken(session *Session, token string) bool {
	if session == nil || token == "" || session.CSRFTokenHash == "" {
		return false
	}
	got := hashToken(token)
	for _, stored := range strings.Split(session.CSRFTokenHash, ",") {
		stored = strings.TrimSpace(stored)
		if stored != "" && subtle.ConstantTimeCompare([]byte(stored), []byte(got)) == 1 {
			return true
		}
	}
	return false
}

func (s *Service) Logout(ctx context.Context, sessionToken string) error {
	session, _, err := s.store.GetSessionByTokenHash(ctx, hashToken(sessionToken))
	if err != nil {
		if err == ErrNotFound {
			return nil
		}
		return err
	}
	return s.store.DeleteSession(ctx, session.ID)
}

func (s *Service) ChangePassword(ctx context.Context, userID, oldPassword, newPassword string) error {
	if err := validatePassword(newPassword); err != nil {
		return err
	}

	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
		return ErrInvalidPassword
	}
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	// Conditional on the hash just verified, so an overlapping admin reset is not overwritten by
	// someone who only knew the previous password.
	if err := s.store.ReplacePasswordHash(ctx, userID, user.PasswordHash, newHash); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrInvalidPassword
		}
		return err
	}
	return s.store.DeleteSessionsForUser(ctx, userID)
}

func (s *Service) CreateUser(ctx context.Context, username, password, role string) (*User, error) {
	if err := validatePassword(password); err != nil {
		return nil, err
	}

	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	return s.store.CreateUser(ctx, username, hash, role)
}

func (s *Service) DisableUser(ctx context.Context, actorID, targetID string) error {
	_ = actorID

	if err := s.store.SetUserStatusGuardingLastAdmin(ctx, targetID, UserStatusDisabled); err != nil {
		return err
	}
	return s.store.DeleteSessionsForUser(ctx, targetID)
}

func (s *Service) EnableUser(ctx context.Context, targetID string) error {
	return s.store.SetUserStatus(ctx, targetID, UserStatusActive)
}

func (s *Service) SetRole(ctx context.Context, actorID, targetID, role string) error {
	_ = actorID

	if err := s.store.SetUserRoleGuardingLastAdmin(ctx, targetID, role); err != nil {
		return err
	}
	return s.store.DeleteSessionsForUser(ctx, targetID)
}

func (s *Service) ResetPassword(ctx context.Context, targetID, newPassword string) error {
	if err := validatePassword(newPassword); err != nil {
		return err
	}

	if err := s.setPassword(ctx, targetID, newPassword); err != nil {
		return err
	}
	return s.store.DeleteSessionsForUser(ctx, targetID)
}

func (s *Service) SetPermissions(ctx context.Context, targetID string, allowedEndpoints, allowedModels []string) error {
	if _, err := s.store.GetUserByID(ctx, targetID); err != nil {
		return err
	}
	return s.store.SetUserPermissions(ctx, targetID, allowedEndpoints, allowedModels)
}

func (s *Service) SetBillingProfile(ctx context.Context, targetID, companyName, address, attn string) error {
	user, err := s.store.GetUserByID(ctx, targetID)
	if err != nil {
		return err
	}
	if user.Role != RoleUser {
		return ErrInvalidBillingProfile
	}
	companyName = strings.TrimSpace(companyName)
	address = strings.TrimSpace(address)
	attn = strings.TrimSpace(attn)
	if strings.ContainsRune(companyName, '\x00') ||
		strings.ContainsRune(address, '\x00') ||
		strings.ContainsRune(attn, '\x00') ||
		len([]rune(companyName)) > 200 ||
		len([]rune(attn)) > 200 ||
		len([]rune(address)) > 1000 {
		return ErrInvalidBillingProfile
	}
	return s.store.SetUserBillingProfile(ctx, targetID, companyName, address, attn)
}

func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	return s.store.ListUsers(ctx)
}

func (s *Service) GetUserByID(ctx context.Context, userID string) (*User, error) {
	return s.store.GetUserByID(ctx, userID)
}

func (s *Service) RevokeSessions(ctx context.Context, targetID string) error {
	if _, err := s.store.GetUserByID(ctx, targetID); err != nil {
		return err
	}
	return s.store.DeleteSessionsForUser(ctx, targetID)
}

func (s *Service) setPassword(ctx context.Context, userID, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.store.SetPasswordHash(ctx, userID, hash)
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func validatePassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return ErrPasswordRequired
	}
	if len([]rune(password)) < minPasswordLength {
		return ErrPasswordTooWeak
	}
	return nil
}

func generateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
