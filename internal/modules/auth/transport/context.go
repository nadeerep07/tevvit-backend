package transport

import (
	"context"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

type identityContextKey struct{}

// WithIdentity attaches an authenticated domain.Identity to the context.
func WithIdentity(ctx context.Context, id domain.Identity) context.Context {
	return context.WithValue(ctx, identityContextKey{}, id)
}

// IdentityFromContext retrieves the authenticated domain.Identity from the context.
func IdentityFromContext(ctx context.Context) (domain.Identity, bool) {
	id, ok := ctx.Value(identityContextKey{}).(domain.Identity)
	return id, ok
}
