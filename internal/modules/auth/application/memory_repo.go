package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

// InMemoryUserRepository is a thread-safe UserRepository for local dev and unit tests.
type InMemoryUserRepository struct {
	mu          sync.RWMutex
	usersByID   map[string]domain.User
	usersByMail map[string]string
	memberships map[string][]domain.Membership
}

// NewInMemoryUserRepository creates an empty in-memory user repository.
func NewInMemoryUserRepository() *InMemoryUserRepository {
	return &InMemoryUserRepository{
		usersByID:   make(map[string]domain.User),
		usersByMail: make(map[string]string),
		memberships: make(map[string][]domain.Membership),
	}
}

// AddUser inserts or replaces a user in the in-memory store.
func (r *InMemoryUserRepository) AddUser(u domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	r.usersByID[u.ID] = u
	r.usersByMail[u.Email] = u.ID
}

// AddMembership appends a membership record for a user.
func (r *InMemoryUserRepository) AddMembership(m domain.Membership) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memberships[m.UserID] = append(r.memberships[m.UserID], m)
}

func (r *InMemoryUserRepository) FindByEmail(_ context.Context, email string) (*domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.usersByMail[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return nil, nil
	}
	u := r.usersByID[id]
	return &u, nil
}

func (r *InMemoryUserRepository) FindByID(_ context.Context, userID string) (*domain.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	u, ok := r.usersByID[userID]
	if !ok {
		return nil, nil
	}
	return &u, nil
}

func (r *InMemoryUserRepository) ListActiveMemberships(_ context.Context, userID string) ([]domain.Membership, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	raw := r.memberships[userID]
	out := make([]domain.Membership, 0, len(raw))
	for _, m := range raw {
		if m.Status == domain.MembershipActive {
			out = append(out, m)
		}
	}
	return out, nil
}

// InMemorySessionRepository is a thread-safe SessionRepository supporting atomic rotation and family revocation.
type InMemorySessionRepository struct {
	mu       sync.RWMutex
	byID     map[string]domain.Session
	idByHash map[string]string
}

// NewInMemorySessionRepository creates an empty in-memory session repository.
func NewInMemorySessionRepository() *InMemorySessionRepository {
	return &InMemorySessionRepository{
		byID:     make(map[string]domain.Session),
		idByHash: make(map[string]string),
	}
}

func (r *InMemorySessionRepository) Create(_ context.Context, session domain.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byID[session.ID] = cloneSession(session)
	r.idByHash[session.RefreshTokenHash] = session.ID
	return nil
}

func (r *InMemorySessionRepository) FindByID(_ context.Context, sessionID string) (*domain.Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byID[sessionID]
	if !ok {
		return nil, nil
	}
	cp := cloneSession(s)
	return &cp, nil
}

func (r *InMemorySessionRepository) FindByRefreshTokenHash(_ context.Context, hash string) (*domain.Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.idByHash[hash]
	if !ok {
		return nil, nil
	}
	s, ok := r.byID[id]
	if !ok {
		return nil, nil
	}
	cp := cloneSession(s)
	return &cp, nil
}

// Rotate atomically marks oldSessionID as rotated and inserts newSession.
// If oldSessionID was already rotated or revoked (concurrent replay), revokes the entire family.
func (r *InMemorySessionRepository) Rotate(_ context.Context, oldSessionID string, rotatedAt time.Time, newSession domain.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	old, ok := r.byID[oldSessionID]
	if !ok {
		return domain.ErrInvalidToken
	}
	if old.RotatedAt != nil || old.RevokedAt != nil {
		r.revokeFamilyLocked(old.TokenFamilyID, rotatedAt)
		return domain.ErrRefreshTokenReused
	}

	ts := rotatedAt
	old.RotatedAt = &ts
	r.byID[oldSessionID] = old

	r.byID[newSession.ID] = cloneSession(newSession)
	r.idByHash[newSession.RefreshTokenHash] = newSession.ID
	return nil
}

func (r *InMemorySessionRepository) RevokeByID(_ context.Context, sessionID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.byID[sessionID]
	if !ok {
		return nil
	}
	if s.RevokedAt == nil {
		ts := revokedAt
		s.RevokedAt = &ts
		r.byID[sessionID] = s
	}
	return nil
}

func (r *InMemorySessionRepository) RevokeByTokenFamily(_ context.Context, familyID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.revokeFamilyLocked(familyID, revokedAt)
	return nil
}

func (r *InMemorySessionRepository) RevokeAllByUser(_ context.Context, userID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.byID {
		if s.UserID == userID && s.RevokedAt == nil {
			ts := revokedAt
			s.RevokedAt = &ts
			r.byID[id] = s
		}
	}
	return nil
}

func (r *InMemorySessionRepository) revokeFamilyLocked(familyID string, revokedAt time.Time) {
	for id, s := range r.byID {
		if s.TokenFamilyID == familyID && s.RevokedAt == nil {
			ts := revokedAt
			s.RevokedAt = &ts
			r.byID[id] = s
		}
	}
}

func cloneSession(s domain.Session) domain.Session {
	cp := s
	if s.RotatedAt != nil {
		t := *s.RotatedAt
		cp.RotatedAt = &t
	}
	if s.RevokedAt != nil {
		t := *s.RevokedAt
		cp.RevokedAt = &t
	}
	return cp
}
