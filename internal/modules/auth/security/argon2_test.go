package security

import (
	"strings"
	"testing"
)

func fastTestArgon2Params() Argon2Params {
	return Argon2Params{
		Memory:      8 * 1024, // 8 MiB for fast unit tests
		Iterations:  1,
		Parallelism: 1,
		SaltLength:  16,
		KeyLength:   32,
	}
}

func TestArgon2Hasher_HashAndVerify(t *testing.T) {
	hasher := NewArgon2Hasher(fastTestArgon2Params())

	hash1, err := hasher.Hash("CorrectHorseBatteryStaple!2026")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	if !strings.HasPrefix(hash1, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("unexpected PHC hash prefix: %s", hash1)
	}

	// Random salt must produce different hashes for the same password.
	hash2, err := hasher.Hash("CorrectHorseBatteryStaple!2026")
	if err != nil {
		t.Fatalf("second Hash() error = %v", err)
	}
	if hash1 == hash2 {
		t.Fatalf("expected unique salts to yield distinct hashes")
	}

	ok, err := hasher.Verify("CorrectHorseBatteryStaple!2026", hash1)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if !ok {
		t.Fatalf("Verify() = false, want true for matching password")
	}

	ok, err = hasher.Verify("WrongPassword!2026", hash1)
	if err != nil {
		t.Fatalf("Verify() wrong password error = %v", err)
	}
	if ok {
		t.Fatalf("Verify() = true, want false for wrong password")
	}
}

func TestArgon2Hasher_RejectsEmptyAndMalformedHashes(t *testing.T) {
	hasher := NewArgon2Hasher(fastTestArgon2Params())

	if _, err := hasher.Hash(""); err == nil {
		t.Fatal("expected error when hashing empty password")
	}

	malformed := []string{
		"",
		"not-a-phc-hash",
		"$bcrypt$v=19$m=8192,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=99$m=8192,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=0,t=1,p=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=8192,t=1$c2FsdA$a2V5",
		"$argon2id$v=19$m=8192,t=1,p=1$!!!invalid!!!$a2V5",
	}

	for _, h := range malformed {
		ok, err := hasher.Verify("SomePassword123", h)
		if err == nil || ok {
			t.Errorf("Verify(%q) = (%v, %v), want (false, error)", h, ok, err)
		}
	}
}
