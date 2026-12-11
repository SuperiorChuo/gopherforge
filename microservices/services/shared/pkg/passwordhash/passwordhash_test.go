package passwordhash

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHashAndVerifyArgon2idAndLegacyBcrypt(t *testing.T) {
	fast := Params{Time: 1, Memory: 8 * 1024, Threads: 1}

	// Default algorithm is Argon2id.
	h, err := Hash("CorrectHorseBatteryStaple9!", "", fast, bcrypt.MinCost)
	if err != nil {
		t.Fatalf("Hash default: %v", err)
	}
	if !IsArgon2id(h) {
		t.Fatalf("expected Argon2id hash by default, got %q", h)
	}
	if err := Verify(h, "CorrectHorseBatteryStaple9!"); err != nil {
		t.Fatalf("Verify argon2id failed: %v", err)
	}
	if err := Verify(h, "WrongPassword9!"); err == nil {
		t.Fatal("expected Verify argon2id to reject wrong password")
	}
	if NeedsRehash(h, "") {
		t.Fatal("Argon2id hash must not need rehash when Argon2id is active")
	}

	// Legacy bcrypt hash still verifies and signals NeedsRehash under Argon2id default.
	legacy, err := bcrypt.GenerateFromPassword([]byte("LegacyPass123!"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	if err := Verify(string(legacy), "LegacyPass123!"); err != nil {
		t.Fatalf("Verify legacy bcrypt failed: %v", err)
	}
	if err := Verify(string(legacy), "WrongLegacy123!"); err == nil {
		t.Fatal("expected Verify legacy bcrypt to reject wrong password")
	}
	if !NeedsRehash(string(legacy), "") {
		t.Fatal("legacy bcrypt hash must trigger NeedsRehash under default Argon2id")
	}
	if NeedsRehash(string(legacy), AlgorithmBcrypt) {
		t.Fatal("legacy bcrypt hash must not trigger NeedsRehash when algorithm=bcrypt")
	}

	// Passwords > 72 bytes use Argon2id even when bcrypt is configured (no 72-byte truncation/error).
	longPass := strings.Repeat("Ab1!", 32) // 128 bytes
	longHash, err := Hash(longPass, AlgorithmBcrypt, fast, bcrypt.MinCost)
	if err != nil {
		t.Fatalf("Hash 128-byte password: %v", err)
	}
	if !IsArgon2id(longHash) {
		t.Fatalf("expected >72 byte password to force Argon2id, got %q", longHash)
	}
	if err := Verify(longHash, longPass); err != nil {
		t.Fatalf("Verify 128-byte password failed: %v", err)
	}
	// Changing byte 127 must fail verification (proves full 128 bytes are hashed, not truncated at 72).
	if err := Verify(longHash, longPass[:127]+"?"); err == nil {
		t.Fatal("expected verification to detect change beyond byte 72")
	}
}
