// Package passwordhash provides Argon2id password hashing with transparent
// bcrypt legacy verification so accounts upgrade seamlessly on login without
// silently truncating passwords longer than bcrypt's 72-byte limit.
package passwordhash

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

const (
	AlgorithmArgon2id = "argon2id"
	AlgorithmBcrypt   = "bcrypt"

	argon2SaltBytes = 16
	argon2KeyBytes  = 32
)

// Params controls Argon2id work factors. Defaults follow OWASP recommendations.
type Params struct {
	Time    uint32
	Memory  uint32 // KiB
	Threads uint8
}

// DefaultParams returns OWASP-recommended production Argon2id parameters.
func DefaultParams() Params {
	return Params{
		Time:    3,
		Memory:  64 * 1024, // 64 MiB
		Threads: 2,
	}
}

// HashArgon2id hashes plain into a standard PHC Argon2id string.
func HashArgon2id(plain string, params Params) (string, error) {
	if params.Time == 0 || params.Memory == 0 || params.Threads == 0 {
		params = DefaultParams()
	}
	salt := make([]byte, argon2SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(plain), salt, params.Time, params.Memory, params.Threads, argon2KeyBytes)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		params.Memory,
		params.Time,
		params.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

// Hash hashes plain using the requested algorithm ("argon2id" by default).
// Passwords longer than bcrypt's 72-byte limit automatically use Argon2id so
// long password-manager secrets never fail or silently truncate.
func Hash(plain, algorithm string, params Params, bcryptCost int) (string, error) {
	algo := NormalizeAlgorithm(algorithm)
	if algo == AlgorithmArgon2id || len([]byte(plain)) > 72 {
		return HashArgon2id(plain, params)
	}
	if bcryptCost < bcrypt.MinCost || bcryptCost > bcrypt.MaxCost {
		bcryptCost = bcrypt.DefaultCost
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hashed), nil
}

// Verify checks plain against either an Argon2id PHC hash or a legacy bcrypt hash.
func Verify(encoded, plain string) error {
	if IsArgon2id(encoded) {
		return verifyArgon2id(encoded, plain)
	}
	return bcrypt.CompareHashAndPassword([]byte(encoded), []byte(plain))
}

// IsArgon2id reports whether encoded is an Argon2id PHC hash string.
func IsArgon2id(encoded string) bool {
	return strings.HasPrefix(encoded, "$argon2id$")
}

// NeedsRehash reports whether a verified stored hash should be upgraded to the
// target algorithm (e.g. legacy bcrypt -> Argon2id on login).
func NeedsRehash(encoded, algorithm string) bool {
	if NormalizeAlgorithm(algorithm) == AlgorithmArgon2id {
		return !IsArgon2id(encoded)
	}
	return false
}

// NormalizeAlgorithm normalizes algorithm names, defaulting to Argon2id.
func NormalizeAlgorithm(algorithm string) string {
	switch strings.ToLower(strings.TrimSpace(algorithm)) {
	case AlgorithmBcrypt:
		return AlgorithmBcrypt
	default:
		return AlgorithmArgon2id
	}
}

func verifyArgon2id(encoded, plain string) error {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return errors.New("invalid argon2id hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return errors.New("unsupported argon2id version")
	}
	var memory, iterations uint32
	var threads uint8
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return errors.New("invalid argon2id parameters")
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return errors.New("invalid argon2id parameter value")
		}
		switch k {
		case "m":
			memory = uint32(n)
		case "t":
			iterations = uint32(n)
		case "p":
			if n == 0 || n > 255 {
				return errors.New("invalid argon2id parallelism")
			}
			threads = uint8(n)
		}
	}
	if memory == 0 || iterations == 0 || threads == 0 {
		return errors.New("incomplete argon2id parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return errors.New("invalid argon2id salt")
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return errors.New("invalid argon2id digest")
	}
	actual := argon2.IDKey([]byte(plain), salt, iterations, memory, threads, uint32(len(expected)))
	if subtle.ConstantTimeCompare(actual, expected) != 1 {
		return errors.New("password mismatch")
	}
	return nil
}
