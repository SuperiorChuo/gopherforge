package runtimeconfig

import (
	"context"

	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	sharedruntimeconfig "github.com/go-admin-kit/services/shared/pkg/runtimeconfig"
)

const RuntimeConfigInvalidationChannel = sharedruntimeconfig.InvalidationChannel

// AIProviderSettingKey is edited by system and consumed by the AI service.
const AIProviderSettingKey = "ai.provider"

// WebAuthnSettingKey and LegacyWebAuthnSettingKey are edited by system and consumed by auth.
const (
	WebAuthnSettingKey       = "security.webauthn"
	LegacyWebAuthnSettingKey = "auth.webauthn"
)

func PublishInvalidation(ctx context.Context, key string) error {
	return sharedruntimeconfig.InvalidationHandler{
		Channel: RuntimeConfigInvalidationChannel, IsSupported: isRuntimeConfigInvalidationKey, Refresh: RefreshByKey,
	}.Publish(ctx, key)
}

func RefreshByKey(ctx context.Context, key string) error {
	switch key {
	case SecurityPolicySettingKey:
		return DefaultSecurityPolicyReader().Refresh(ctx)
	case WeatherProviderSettingKey:
		return DefaultWeatherReader().Refresh(ctx)
	case EmailNotificationSettingKey:
		return DefaultEmailNotificationReader().Refresh(ctx)
	default:
		return nil
	}
}

func StartInvalidationListener(ctx context.Context) (*redisstore.StringSubscriber, error) {
	return sharedruntimeconfig.InvalidationHandler{
		Channel: RuntimeConfigInvalidationChannel, IsSupported: isRuntimeConfigInvalidationKey, Refresh: RefreshByKey,
	}.Start(ctx)
}

func isRuntimeConfigInvalidationKey(key string) bool {
	return key == SecurityPolicySettingKey || key == AIProviderSettingKey ||
		key == WeatherProviderSettingKey || key == EmailNotificationSettingKey ||
		key == WebAuthnSettingKey || key == LegacyWebAuthnSettingKey
}
