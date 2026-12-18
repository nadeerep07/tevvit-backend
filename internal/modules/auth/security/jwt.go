package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/domain"
)

const (
	defaultJWTIssuer = "tevvit-api"
	jwtAlgHS256      = "HS256"
	jwtTypeJWT       = "JWT"
)

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// JWTClaims represents the signed payload of a short-lived Tevvit access token.
type JWTClaims struct {
	Issuer    string          `json:"iss"`
	Subject   string          `json:"sub"`
	Audience  domain.Audience `json:"aud"`
	OrgID     string          `json:"org_id,omitempty"`
	Role      domain.RoleKey  `json:"role"`
	SessionID string          `json:"sid"`
	IssuedAt  int64           `json:"iat"`
	ExpiresAt int64           `json:"exp"`
}

// JWTSigner issues and verifies HS256 JWT access tokens using Go stdlib crypto only.
type JWTSigner struct {
	secret       []byte
	issuer       string
	accessTTL    time.Duration
	accessTTLFor func(domain.Identity) time.Duration
	now          func() time.Time
}

// WithAccessTokenTTLResolver selects the access-token lifetime from the authenticated
// session policy. A non-positive resolver result falls back to the constructor TTL.
func (s *JWTSigner) WithAccessTokenTTLResolver(resolve func(domain.Identity) time.Duration) *JWTSigner {
	if resolve != nil {
		s.accessTTLFor = resolve
	}
	return s
}

// NewJWTSigner creates an HS256 JWT signer with the given HMAC secret and access token TTL.
func NewJWTSigner(secret string, accessTTL time.Duration) (*JWTSigner, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("jwt secret must not be empty")
	}
	if accessTTL <= 0 {
		return nil, errors.New("access token TTL must be positive")
	}
	return &JWTSigner{
		secret:    []byte(secret),
		issuer:    defaultJWTIssuer,
		accessTTL: accessTTL,
		now:       time.Now,
	}, nil
}

// WithClock overrides the clock function (intended for deterministic tests).
func (s *JWTSigner) WithClock(now func() time.Time) *JWTSigner {
	if now != nil {
		s.now = now
	}
	return s
}

// Issue signs a short-lived HS256 JWT for the given identity.
func (s *JWTSigner) Issue(identity domain.Identity) (string, int, error) {
	if identity.UserID == "" || identity.SessionID == "" || !identity.Audience.Valid() || !identity.Role.Valid() {
		return "", 0, domain.ErrInvalidToken
	}

	ttl := s.accessTTL
	if s.accessTTLFor != nil {
		if resolved := s.accessTTLFor(identity); resolved > 0 {
			ttl = resolved
		}
	}

	now := s.now().UTC()
	exp := now.Add(ttl)

	headerBytes, err := json.Marshal(jwtHeader{
		Alg: jwtAlgHS256,
		Typ: jwtTypeJWT,
	})
	if err != nil {
		return "", 0, err
	}

	claimsBytes, err := json.Marshal(JWTClaims{
		Issuer:    s.issuer,
		Subject:   identity.UserID,
		Audience:  identity.Audience,
		OrgID:     identity.ActiveOrganizationID,
		Role:      identity.Role,
		SessionID: identity.SessionID,
		IssuedAt:  now.Unix(),
		ExpiresAt: exp.Unix(),
	})
	if err != nil {
		return "", 0, err
	}

	headerB64 := base64.RawURLEncoding.EncodeToString(headerBytes)
	payloadB64 := base64.RawURLEncoding.EncodeToString(claimsBytes)
	signingInput := headerB64 + "." + payloadB64

	sig := s.sign(signingInput)
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)

	return signingInput + "." + sigB64, int(ttl.Seconds()), nil
}

// Verify strictly validates an HS256 JWT signature, header, issuer, claims, and expiration.
func (s *JWTSigner) Verify(token string) (domain.Identity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	headerJSON, err := base64.RawURLEncoding.Strict().DecodeString(parts[0])
	if err != nil {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	var hdr jwtHeader
	if err := json.Unmarshal(headerJSON, &hdr); err != nil {
		return domain.Identity{}, domain.ErrInvalidToken
	}
	if hdr.Alg != jwtAlgHS256 || hdr.Typ != jwtTypeJWT {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	providedSig, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil {
		return domain.Identity{}, domain.ErrInvalidToken
	}
	expectedSig := s.sign(parts[0] + "." + parts[1])
	if !hmac.Equal(providedSig, expectedSig) {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	payloadJSON, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	var claims JWTClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	if claims.Issuer != s.issuer ||
		claims.Subject == "" ||
		claims.SessionID == "" ||
		!claims.Audience.Valid() ||
		!claims.Role.Valid() {
		return domain.Identity{}, domain.ErrInvalidToken
	}

	if s.now().UTC().Unix() >= claims.ExpiresAt {
		return domain.Identity{}, domain.ErrTokenExpired
	}

	return domain.Identity{
		UserID:               claims.Subject,
		SessionID:            claims.SessionID,
		Audience:             claims.Audience,
		ActiveOrganizationID: claims.OrgID,
		Role:                 claims.Role,
		Permissions:          domain.PermissionsForRole(claims.Role),
	}, nil
}

func (s *JWTSigner) sign(signingInput string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}
