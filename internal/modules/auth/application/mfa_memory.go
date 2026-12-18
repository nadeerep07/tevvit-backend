package application

import (
	"context"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

// InMemoryMFAStore is an MFAStore for local development and tests. It keeps the user's
// MFAEnabled flag in sync through the in-memory user repository.
type InMemoryMFAStore struct {
	mu       sync.Mutex
	users    *InMemoryUserRepository
	totp     map[string]TOTPRecord
	recovery map[string]map[string]bool // userID -> hash -> used
}

// NewInMemoryMFAStore creates an empty store bound to users.
func NewInMemoryMFAStore(users *InMemoryUserRepository) *InMemoryMFAStore {
	return &InMemoryMFAStore{users: users, totp: map[string]TOTPRecord{}, recovery: map[string]map[string]bool{}}
}

func (m *InMemoryMFAStore) setEnabled(userID string, enabled bool) {
	if m.users == nil {
		return
	}
	m.users.mu.Lock()
	defer m.users.mu.Unlock()
	if u, ok := m.users.usersByID[userID]; ok {
		u.MFAEnabled = enabled
		m.users.usersByID[userID] = u
	}
}

func (m *InMemoryMFAStore) GetTOTP(_ context.Context, userID string) (*TOTPRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.totp[userID]
	if !ok {
		return nil, nil
	}
	return &rec, nil
}

func (m *InMemoryMFAStore) SavePendingTOTP(_ context.Context, rec TOTPRecord, hashes []string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.totp[rec.UserID]; ok && old.VerifiedAt != nil {
		return domain.ErrMFAAlreadyEnabled
	}
	rec.VerifiedAt, rec.LastUsedStep = nil, nil
	m.totp[rec.UserID] = rec
	codes := map[string]bool{}
	for _, h := range hashes {
		codes[h] = false
	}
	m.recovery[rec.UserID] = codes
	return nil
}

func (m *InMemoryMFAStore) ConfirmTOTP(_ context.Context, userID string, step int64, now time.Time) error {
	m.mu.Lock()
	rec, ok := m.totp[userID]
	if !ok {
		m.mu.Unlock()
		return domain.ErrMFACodeInvalid
	}
	rec.VerifiedAt, rec.LastUsedStep = &now, &step
	m.totp[userID] = rec
	m.mu.Unlock()
	m.setEnabled(userID, true)
	return nil
}

func (m *InMemoryMFAStore) UseTOTPStep(_ context.Context, userID string, step int64, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.totp[userID]
	if !ok || rec.VerifiedAt == nil || (rec.LastUsedStep != nil && step <= *rec.LastUsedStep) {
		return false, nil
	}
	rec.LastUsedStep = &step
	m.totp[userID] = rec
	return true, nil
}

func (m *InMemoryMFAStore) UseRecoveryCode(_ context.Context, userID, codeHash string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	used, ok := m.recovery[userID][codeHash]
	if !ok || used {
		return false, nil
	}
	m.recovery[userID][codeHash] = true
	return true, nil
}

func (m *InMemoryMFAStore) CountUnusedRecoveryCodes(_ context.Context, userID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, used := range m.recovery[userID] {
		if !used {
			n++
		}
	}
	return n, nil
}

func (m *InMemoryMFAStore) ResetMFA(_ context.Context, userID string, _ time.Time) error {
	m.mu.Lock()
	delete(m.totp, userID)
	delete(m.recovery, userID)
	m.mu.Unlock()
	m.setEnabled(userID, false)
	return nil
}
