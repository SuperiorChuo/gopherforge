package middleware

import (
	"time"

	sharedruntimeconfig "github.com/go-admin-kit/services/shared/pkg/runtimeconfig"
)

func LoginLimitConfigFromPolicy(policy sharedruntimeconfig.SecurityPolicy) LoginLimitConfig {
	return LoginLimitConfig{
		Window:               time.Duration(policy.LoginLimitWindowMinutes) * time.Minute,
		MaxFailures:          policy.LoginLimitMaxFailures,
		LockDuration:         time.Duration(policy.LoginLimitLockMinutes) * time.Minute,
		KeyPrefix:            "login_limit",
		IPShieldWindow:       time.Duration(policy.LoginIPShieldWindowMinutes) * time.Minute,
		IPShieldMaxFailures:  policy.LoginIPShieldMaxFailures,
		IPShieldBlockMinutes: time.Duration(policy.LoginIPShieldBlockMinutes) * time.Minute,
	}
}
