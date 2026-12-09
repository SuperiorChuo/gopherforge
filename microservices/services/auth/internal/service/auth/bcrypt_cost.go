package auth

import "golang.org/x/crypto/bcrypt"

// bcryptCost defaults to bcrypt.DefaultCost (10) in production; unit tests
// override it to bcrypt.MinCost in bcrypt_cost_test.go to keep -race test runs fast.
var bcryptCost = bcrypt.DefaultCost
