package application

import (
	"context"
	"errors"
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

// UpdatePassword updates a user's password hash, must_change_password flag, and password_changed_at timestamp.
func (r *InMemoryUserRepository) UpdatePassword(_ context.Context, userID, passwordHash string, mustChange bool, changedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.usersByID[userID]
	if !ok {
		return domain.ErrInvalidToken
	}
	ts := changedAt.UTC()
	u.PasswordHash = passwordHash
	u.MustChangePassword = mustChange
	u.PasswordChangedAt = &ts
	u.UpdatedAt = ts
	r.usersByID[userID] = u
	return nil
}

// UpdateFullName updates a user's full name in-memory.
func (r *InMemoryUserRepository) UpdateFullName(_ context.Context, userID, fullName string, updatedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.usersByID[userID]
	if !ok {
		return domain.ErrInvalidToken
	}
	u.FullName = strings.TrimSpace(fullName)
	u.UpdatedAt = updatedAt.UTC()
	r.usersByID[userID] = u
	return nil
}

// ListMembershipsByOrganization returns all memberships (active or inactive) for orgID alongside their User.
func (r *InMemoryUserRepository) ListMembershipsByOrganization(_ context.Context, orgID string) ([]domain.Membership, map[string]domain.User) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	mems := make([]domain.Membership, 0)
	users := make(map[string]domain.User)
	for uid, list := range r.memberships {
		for _, m := range list {
			if m.OrganizationID == orgID {
				mems = append(mems, m)
				if u, ok := r.usersByID[uid]; ok {
					users[uid] = u
				}
			}
		}
	}
	return mems, users
}

// UpsertMembership inserts or updates a membership for (userID, orgID).
func (r *InMemoryUserRepository) UpsertMembership(m domain.Membership) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.memberships[m.UserID]
	for i := range list {
		if list[i].OrganizationID == m.OrganizationID {
			list[i].RoleKey = m.RoleKey
			list[i].Status = m.Status
			list[i].UpdatedAt = m.UpdatedAt
			r.memberships[m.UserID] = list
			return
		}
	}
	r.memberships[m.UserID] = append(list, m)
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

// MarkUsed records the first authenticated request of a session.
func (r *InMemorySessionRepository) MarkUsed(_ context.Context, sessionID string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.byID[sessionID]; ok && s.FirstUsedAt == nil {
		ts := now.UTC()
		s.FirstUsedAt = &ts
		r.byID[sessionID] = s
	}
	return nil
}

// dropUnusedSuccessorsLocked reports whether old's replacement never arrived: nothing issued after
// it was ever used. Those sessions are revoked so only the new one counts.
func (r *InMemorySessionRepository) dropUnusedSuccessorsLocked(old, next domain.Session, now time.Time) bool {
	if !next.RecoverLostRefresh || old.RevokedAt != nil || old.RotatedAt == nil {
		return false
	}
	var unused []string
	for id, s := range r.byID {
		if id == old.ID || s.TokenFamilyID != old.TokenFamilyID || s.CreatedAt.Before(*old.RotatedAt) {
			continue
		}
		if s.FirstUsedAt != nil || s.RotatedAt != nil {
			return false
		}
		unused = append(unused, id)
	}
	for _, id := range unused {
		s := r.byID[id]
		if s.RevokedAt == nil {
			ts := now.UTC()
			s.RevokedAt = &ts
			r.byID[id] = s
		}
	}
	return true
}

func (r *InMemorySessionRepository) TouchActivity(_ context.Context, sessionID string, now time.Time, idleTimeout time.Duration) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.byID[sessionID]
	if !ok || s.ExpiryError(now, domain.SessionPolicy{IdleTimeout: idleTimeout}) != nil || s.RotatedAt != nil || s.RevokedAt != nil {
		return false, nil
	}
	s.LastActivityAt = now.UTC()
	r.byID[sessionID] = s
	return true, nil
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
	if old.Reused(rotatedAt.UTC(), newSession.RotationGrace) && !r.dropUnusedSuccessorsLocked(old, newSession, rotatedAt) {
		r.revokeFamilyLocked(old.TokenFamilyID, rotatedAt)
		return domain.ErrRefreshTokenReused
	}
	ts := rotatedAt.UTC()
	absoluteExpiry := old.AbsoluteExpiresAt
	if absoluteExpiry.IsZero() {
		absoluteExpiry = old.ExpiresAt
	}
	if !ts.Before(absoluteExpiry) {
		return domain.ErrSessionAbsoluteExpired
	}
	if !ts.Before(old.ExpiresAt) {
		return domain.ErrTokenExpired
	}
	if newSession.PolicyIdleTimeout > 0 && !ts.Before(old.LastActivityAt.Add(newSession.PolicyIdleTimeout)) {
		return domain.ErrSessionIdleExpired
	}
	if !newSession.AbsoluteExpiresAt.Equal(absoluteExpiry) || newSession.TokenFamilyID != old.TokenFamilyID || newSession.PolicyKey != old.PolicyKey {
		return errors.New("rotated session must preserve family deadline and policy")
	}
	newSession.LastActivityAt = old.LastActivityAt

	if old.RotatedAt == nil { // a second use must not extend the grace period
		old.RotatedAt = &ts
		r.byID[oldSessionID] = old
	}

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

func (r *InMemorySessionRepository) RevokeOtherByUser(_ context.Context, userID, keepSessionID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.byID {
		if s.UserID == userID && s.ID != keepSessionID && s.RevokedAt == nil {
			ts := revokedAt
			s.RevokedAt = &ts
			r.byID[id] = s
		}
	}
	return nil
}

func (r *InMemorySessionRepository) RevokeByOrganization(_ context.Context, organizationID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.byID {
		if s.ActiveOrganizationID == organizationID && s.RevokedAt == nil {
			ts := revokedAt
			s.RevokedAt = &ts
			r.byID[id] = s
		}
	}
	return nil
}

func (r *InMemorySessionRepository) RevokeByUserAndOrganization(_ context.Context, userID, organizationID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.byID {
		if s.UserID == userID && s.ActiveOrganizationID == organizationID && s.RevokedAt == nil {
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

// InMemoryPasswordResetTokenRepository is a thread-safe in-memory PasswordResetTokenRepository.
type InMemoryPasswordResetTokenRepository struct {
	mu       sync.Mutex
	byID     map[string]domain.PasswordResetToken
	idByHash map[string]string
}

// NewInMemoryPasswordResetTokenRepository constructs an empty InMemoryPasswordResetTokenRepository.
func NewInMemoryPasswordResetTokenRepository() *InMemoryPasswordResetTokenRepository {
	return &InMemoryPasswordResetTokenRepository{
		byID:     make(map[string]domain.PasswordResetToken),
		idByHash: make(map[string]string),
	}
}

func (r *InMemoryPasswordResetTokenRepository) CreateAndSupersede(_ context.Context, token domain.PasswordResetToken, supersededAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	ts := supersededAt.UTC()
	for id, existing := range r.byID {
		if existing.UserID == token.UserID && existing.Audience == token.Audience && existing.ConsumedAt == nil && existing.SupersededAt == nil {
			existing.SupersededAt = &ts
			r.byID[id] = existing
		}
	}

	cp := token
	r.byID[token.ID] = cp
	r.idByHash[token.TokenHash] = token.ID
	return nil
}

func (r *InMemoryPasswordResetTokenRepository) ConsumeValid(_ context.Context, tokenHash string, audience domain.Audience, now time.Time) (*domain.PasswordResetToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.idByHash[tokenHash]
	if !ok {
		return nil, nil
	}
	tok, ok := r.byID[id]
	if !ok || tok.Audience != audience || !tok.IsUsable(now.UTC()) {
		return nil, nil
	}
	ts := now.UTC()
	tok.ConsumedAt = &ts
	r.byID[id] = tok
	cp := tok
	return &cp, nil
}
