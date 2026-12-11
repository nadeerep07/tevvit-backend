package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2Params configures Argon2id memory, time, parallelism, salt, and key sizes.
type Argon2Params struct {
	Memory      uint32 // KiB (65536 = 64 MiB)
	Iterations  uint32 // time cost
	Parallelism uint8  // threads
	SaltLength  uint32 // bytes
	KeyLength   uint32 // bytes
}

// DefaultArgon2Params returns OWASP-recommended Argon2id parameters for production.
func DefaultArgon2Params() Argon2Params {
	return Argon2Params{
		Memory:      64 * 1024, // 64 MiB
		Iterations:  3,
		Parallelism: 2,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// Argon2Hasher hashes and verifies passwords using Argon2id in PHC string format.
type Argon2Hasher struct {
	params Argon2Params
}

// NewArgon2Hasher constructs an Argon2Hasher, filling zero fields with safe defaults.
func NewArgon2Hasher(params Argon2Params) *Argon2Hasher {
	def := DefaultArgon2Params()
	if params.Memory == 0 {
		params.Memory = def.Memory
	}
	if params.Iterations == 0 {
		params.Iterations = def.Iterations
	}
	if params.Parallelism == 0 {
		params.Parallelism = def.Parallelism
	}
	if params.SaltLength == 0 {
		params.SaltLength = def.SaltLength
	}
	if params.KeyLength == 0 {
		params.KeyLength = def.KeyLength
	}
	return &Argon2Hasher{params: params}
}

// Hash derives an Argon2id PHC string hash ($argon2id$v=19$m=...,t=...,p=...$<salt>$<hash>).
func (h *Argon2Hasher) Hash(password string) (string, error) {
	if password == "" {
		return "", errors.New("password must not be empty")
	}

	salt := make([]byte, h.params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	key := argon2.IDKey(
		[]byte(password),
		salt,
		h.params.Iterations,
		h.params.Memory,
		h.params.Parallelism,
		h.params.KeyLength,
	)

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Key := base64.RawStdEncoding.EncodeToString(key)

	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		h.params.Memory,
		h.params.Iterations,
		h.params.Parallelism,
		b64Salt,
		b64Key,
	), nil
}

// Verify compares a plaintext password against a PHC-encoded Argon2id hash in constant time.
func (h *Argon2Hasher) Verify(password, encodedHash string) (bool, error) {
	if password == "" || encodedHash == "" {
		return false, errors.New("password and hash must not be empty")
	}

	params, salt, expectedKey, err := decodePHCHash(encodedHash)
	if err != nil {
		return false, err
	}

	computed := argon2.IDKey(
		[]byte(password),
		salt,
		params.Iterations,
		params.Memory,
		params.Parallelism,
		params.KeyLength,
	)

	if subtle.ConstantTimeCompare(computed, expectedKey) == 1 {
		return true, nil
	}
	return false, nil
}

func decodePHCHash(encodedHash string) (Argon2Params, []byte, []byte, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return Argon2Params{}, nil, nil, errors.New("malformed argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Argon2Params{}, nil, nil, errors.New("unsupported argon2id version")
	}

	var params Argon2Params
	paramTokens := strings.Split(parts[3], ",")
	if len(paramTokens) != 3 {
		return Argon2Params{}, nil, nil, errors.New("malformed argon2id parameters")
	}

	for _, tok := range paramTokens {
		kv := strings.SplitN(tok, "=", 2)
		if len(kv) != 2 {
			return Argon2Params{}, nil, nil, errors.New("malformed argon2id parameter token")
		}
		val, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil || val == 0 {
			return Argon2Params{}, nil, nil, errors.New("invalid argon2id parameter value")
		}
		switch kv[0] {
		case "m":
			params.Memory = uint32(val)
		case "t":
			params.Iterations = uint32(val)
		case "p":
			if val > 255 {
				return Argon2Params{}, nil, nil, errors.New("argon2id parallelism out of range")
			}
			params.Parallelism = uint8(val)
		default:
			return Argon2Params{}, nil, nil, errors.New("unknown argon2id parameter")
		}
	}
	if params.Memory == 0 || params.Iterations == 0 || params.Parallelism == 0 {
		return Argon2Params{}, nil, nil, errors.New("incomplete argon2id parameters")
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return Argon2Params{}, nil, nil, errors.New("invalid argon2id salt encoding")
	}

	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return Argon2Params{}, nil, nil, errors.New("invalid argon2id key encoding")
	}

	params.SaltLength = uint32(len(salt))
	params.KeyLength = uint32(len(key))
	return params, salt, key, nil
}
