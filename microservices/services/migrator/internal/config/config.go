package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	envsecret "github.com/go-admin-kit/services/shared/pkg/envsecret"
	secretstrength "github.com/go-admin-kit/services/shared/pkg/secretstrength"
	"gopkg.in/yaml.v3"
)

type Config struct {
	App      AppCfg         `yaml:"app"`
	Database DatabaseConfig `yaml:"database"`
}

type AppCfg struct {
	Env string `yaml:"env"`
}

type DatabaseConfig struct {
	Driver   string `yaml:"driver"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	DBName   string `yaml:"dbname"`
	SSLMode  string `yaml:"sslmode"`
}

// GetDSN returns the PostgreSQL connection string for migrations.
func (c *DatabaseConfig) GetDSN() string {
	sslMode := strings.TrimSpace(c.SSLMode)
	if sslMode == "" {
		sslMode = "disable"
	}
	dsn := fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s TimeZone=Asia/Shanghai",
		c.Host, c.Port, c.User, c.DBName, sslMode)
	if c.Password != "" {
		dsn += " password=" + c.Password
	}
	if sp := os.Getenv("DB_SEARCH_PATH"); sp != "" {
		dsn += " search_path=" + sp
	}
	return dsn
}

var Cfg Config

// LoadConfig loads migrator configuration from YAML and applies environment/secret overrides.
func LoadConfig(filePath string) error {
	file, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	var parsed Config
	if err := yaml.Unmarshal(file, &parsed); err != nil {
		return fmt.Errorf("failed to unmarshal config: %w", err)
	}
	replaceEnvVars(&parsed)
	Cfg = parsed
	return nil
}

// Validate checks required database fields and enforces strong DB credentials in production.
func Validate() error {
	if strings.TrimSpace(Cfg.Database.Host) == "" {
		return fmt.Errorf("database.host must be set")
	}
	if Cfg.Database.Port <= 0 {
		return fmt.Errorf("database.port must be positive")
	}
	if strings.TrimSpace(Cfg.Database.User) == "" {
		return fmt.Errorf("database.user must be set")
	}
	if strings.TrimSpace(Cfg.Database.DBName) == "" {
		return fmt.Errorf("database.dbname must be set")
	}
	if secretstrength.IsProductionEnv(Cfg.App.Env) && secretstrength.IsWeakCredential(Cfg.Database.Password) {
		return fmt.Errorf("production safety checks failed: database.password must not be empty, default, weak, or placeholder")
	}
	return nil
}

func replaceEnvVars(cfg *Config) {
	cfg.App.Env = getEnvString("APP_ENV", cfg.App.Env)
	cfg.Database.Driver = getEnvString("DB_DRIVER", cfg.Database.Driver)
	cfg.Database.Host = getEnvString("DB_HOST", cfg.Database.Host)
	cfg.Database.Port = getEnvInt("DB_PORT", cfg.Database.Port)
	cfg.Database.User = getEnvString("DB_USER", cfg.Database.User)
	cfg.Database.Password = envsecret.Get("DB_PASSWORD", cfg.Database.Password)
	cfg.Database.DBName = getEnvString("DB_NAME", cfg.Database.DBName)
	cfg.Database.SSLMode = getEnvString("DB_SSLMODE", cfg.Database.SSLMode)
}

func getEnvString(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}
