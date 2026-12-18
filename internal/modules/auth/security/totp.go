package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// RFC 6238 parameters used by every common authenticator app (Google Authenticator,
// Microsoft Authenticator, 1Password, Authy): SHA-1, 6 digits, 30-second steps.
const (
	TOTPPeriod     = 30
	TOTPDigits     = 6
	TOTPSecretSize = 20 // 160-bit secret, as recommended by RFC 4226
	TOTPSkewSteps  = 1  // accept the previous and next step for clock drift
	RecoveryCodes  = 10
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrMFAKeyInvalid means MFA_ENCRYPTION_KEY is missing or not 32 bytes of hex.
var ErrMFAKeyInvalid = errors.New("MFA_ENCRYPTION_KEY must be 64 hex characters (32 bytes)")

// NewTOTPSecret returns a random 160-bit secret encoded as base32 (no padding).
func NewTOTPSecret() (string, error) {
	raw := make([]byte, TOTPSecretSize)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return b32.EncodeToString(raw), nil
}

// TOTPStep returns the RFC 6238 time step for t.
func TOTPStep(t time.Time) int64 {
	return t.Unix() / TOTPPeriod
}

// TOTPCode computes the code for a base32 secret at a given step.
func TOTPCode(secretBase32 string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secretBase32)))
	if err != nil {
		return "", fmt.Errorf("decode totp secret: %w", err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000), nil
}

// MatchTOTP returns the step that code matches within ±TOTPSkewSteps of now, or ok=false.
// Callers must still reject a step that is not greater than the last used step (replay).
func MatchTOTP(secretBase32, code string, now time.Time) (step int64, ok bool) {
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	current := TOTPStep(now)
	matched := int64(-1)
	for delta := -TOTPSkewSteps; delta <= TOTPSkewSteps; delta++ {
		candidate := current + int64(delta)
		expected, err := TOTPCode(secretBase32, candidate)
		if err != nil {
			return 0, false
		}
		// Check every candidate without early exit to keep timing uniform.
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 && candidate > matched {
			matched = candidate
		}
	}
	if matched < 0 {
		return 0, false
	}
	return matched, true
}

// TOTPProvisioningURI builds the otpauth:// URI that authenticator apps scan as a QR code.
func TOTPProvisioningURI(issuer, accountEmail, secretBase32 string) string {
	label := url.PathEscape(issuer + ":" + accountEmail)
	q := url.Values{}
	q.Set("secret", secretBase32)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// NewRecoveryCodes returns n single-use codes formatted "xxxxx-xxxxx" (base32, lowercase).
func NewRecoveryCodes(n int) ([]string, error) {
	codes := make([]string, 0, n)
	for i := 0; i < n; i++ {
		raw := make([]byte, 7) // 56 bits, 10 base32 characters after trimming
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("generate recovery code: %w", err)
		}
		s := strings.ToLower(b32.EncodeToString(raw))[:10]
		codes = append(codes, s[:5]+"-"+s[5:])
	}
	return codes, nil
}

// NormalizeRecoveryCode lowercases a code and removes spaces and dashes.
func NormalizeRecoveryCode(code string) string {
	r := strings.NewReplacer("-", "", " ", "")
	return strings.ToLower(r.Replace(strings.TrimSpace(code)))
}

// MFACipher encrypts TOTP secrets (AES-256-GCM) and hashes recovery codes (HMAC-SHA256)
// with keys derived from MFA_ENCRYPTION_KEY. It never logs or returns key material.
type MFACipher struct {
	aead       cipher.AEAD
	pepper     []byte
	KeyVersion int16
}

// NewMFACipher parses a 32-byte hex key.
func NewMFACipher(hexKey string) (*MFACipher, error) {
	key, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil || len(key) != 32 {
		return nil, ErrMFAKeyInvalid
	}
	encKey := deriveKey(key, "tevvit-mfa-secret-encryption-v1")
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &MFACipher{aead: aead, pepper: deriveKey(key, "tevvit-mfa-recovery-pepper-v1"), KeyVersion: 1}, nil
}

func deriveKey(master []byte, label string) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(label))
	return mac.Sum(nil)
}

// Encrypt seals a secret bound to userID (as additional data), returning ciphertext and nonce.
func (c *MFACipher) Encrypt(userID, secret string) (ciphertext, nonce []byte, err error) {
	nonce = make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return c.aead.Seal(nil, nonce, []byte(secret), []byte(userID)), nonce, nil
}

// Decrypt opens a secret sealed for userID.
func (c *MFACipher) Decrypt(userID string, ciphertext, nonce []byte) (string, error) {
	plain, err := c.aead.Open(nil, nonce, ciphertext, []byte(userID))
	if err != nil {
		return "", errors.New("decrypt totp secret: authentication failed")
	}
	return string(plain), nil
}

// HashRecoveryCode returns a keyed hash of a normalized recovery code bound to userID.
func (c *MFACipher) HashRecoveryCode(userID, code string) string {
	mac := hmac.New(sha256.New, c.pepper)
	mac.Write([]byte(userID))
	mac.Write([]byte{0})
	mac.Write([]byte(NormalizeRecoveryCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}
