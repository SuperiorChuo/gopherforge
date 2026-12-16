package redis

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	goredis "github.com/redis/go-redis/v9"
)

func sentinelSetting(key string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(key + "_FILE")); path != "" {
		raw, err := os.ReadFile(path)
		value := strings.TrimSpace(string(raw))
		if err != nil || value == "" {
			return "", fmt.Errorf("%s_FILE must point to a readable, non-empty file", key)
		}
		return value, nil
	}
	if key == "REDIS_SENTINEL_PASSWORD" {
		return envsecret.Get(key, ""), nil
	}
	return strings.TrimSpace(os.Getenv(key)), nil
}

// NewClient builds a lazy client and reports whether it uses Sentinel. Optional
// consumers receive a nil client if neither a direct host nor Sentinel is set.
func NewClient(cfg Config) (client *goredis.Client, sentinel bool, err error) {
	seeds, err := sentinelSetting("REDIS_SENTINEL_ADDRS")
	if err != nil {
		return nil, false, err
	}
	master, err := sentinelSetting("REDIS_SENTINEL_MASTER")
	if err != nil {
		return nil, false, err
	}
	password, err := sentinelSetting("REDIS_SENTINEL_PASSWORD")
	if err != nil {
		return nil, false, err
	}
	username, err := sentinelSetting("REDIS_SENTINEL_USERNAME")
	if err != nil {
		return nil, false, err
	}
	if seeds == "" && master == "" && password == "" && username == "" {
		if cfg.Host == "" {
			return nil, false, nil
		}
		host := cfg.Host
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
		return goredis.NewClient(&goredis.Options{
			Addr:     net.JoinHostPort(host, strconv.Itoa(cfg.Port)),
			Password: cfg.Password,
			DB:       cfg.DB,
			PoolSize: cfg.PoolSize,
		}), false, nil
	}
	if seeds == "" || master == "" || password == "" {
		return nil, false, fmt.Errorf("redis sentinel requires REDIS_SENTINEL_ADDRS, REDIS_SENTINEL_MASTER and REDIS_SENTINEL_PASSWORD")
	}
	addrs := strings.Split(seeds, ",")
	for i, addr := range addrs {
		addrs[i] = strings.TrimSpace(addr)
		host, port, err := net.SplitHostPort(addrs[i])
		n, portErr := strconv.Atoi(port)
		if err != nil || host == "" || strings.ContainsAny(host, " \t\r\n/@") || portErr != nil || n < 1 || n > 65535 {
			return nil, false, fmt.Errorf("REDIS_SENTINEL_ADDRS entry %d must be host:port", i+1)
		}
	}
	return goredis.NewFailoverClient(&goredis.FailoverOptions{
		MasterName:       master,
		SentinelAddrs:    addrs,
		SentinelUsername: username,
		SentinelPassword: password,
		Password:         cfg.Password,
		DB:               cfg.DB,
		PoolSize:         cfg.PoolSize,
	}), true, nil
}
