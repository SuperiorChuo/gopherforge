package auth

import (
	"github.com/go-admin-kit/services/auth/internal/config"
	"github.com/go-admin-kit/services/shared/pkg/passwordhash"
)

const (
	PasswordHashAlgorithmBcrypt   = passwordhash.AlgorithmBcrypt
	PasswordHashAlgorithmArgon2id = passwordhash.AlgorithmArgon2id
)

// Argon2id parameters default to OWASP-recommended production values; unit tests
// lower them in bcrypt_cost_test.go to keep -race runs fast.
var (
	argon2Time    uint32 = 3
	argon2Memory  uint32 = 64 * 1024 // 64 MiB
	argon2Threads uint8  = 2
)

// HashPassword hashes a plaintext password using the configured algorithm
// (Argon2id by default). Passwords longer than bcrypt's 72-byte limit always
// use Argon2id so long password-manager secrets are never silently truncated.
func HashPassword(plain string) (string, error) {
	return passwordhash.Hash(
		plain,
		configuredPasswordHashAlgorithm(),
		passwordhash.Params{
			Time:    argon2Time,
			Memory:  argon2Memory,
			Threads: argon2Threads,
		},
		bcryptCost,
	)
}

// VerifyPasswordHash verifies plain against either an Argon2id PHC string or a legacy bcrypt hash.
func VerifyPasswordHash(encoded, plain string) error {
	return passwordhash.Verify(encoded, plain)
}

// NeedsPasswordRehash reports whether a verified stored hash should be upgraded
// to the currently configured algorithm (e.g. legacy bcrypt -> argon2id on login).
func NeedsPasswordRehash(encoded string) bool {
	return passwordhash.NeedsRehash(encoded, configuredPasswordHashAlgorithm())
}

func configuredPasswordHashAlgorithm() string {
	return passwordhash.NormalizeAlgorithm(config.Cfg.Security.PasswordHashAlgorithm)
}
