package auth

import "golang.org/x/crypto/bcrypt"

func init() {
	bcryptCost = bcrypt.MinCost
	argon2Time = 1
	argon2Memory = 8 * 1024
	argon2Threads = 1
}
