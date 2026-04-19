package config

import (
	"os"
	"strconv"
)

type Config struct {
	HTTPAddr     string
	DBPath       string
	MFAPIBaseURL string
	LogLevel     string

	RLPerSecond int
	RLPerMinute int
	RLPerHour   int

	SyncCron string
}

func Load() Config {
	return Config{
		HTTPAddr:     getEnv("HTTP_ADDR", ":8080"),
		DBPath:       getEnv("DB_PATH", "./data/mfa.db"),
		MFAPIBaseURL: getEnv("MFAPI_BASE_URL", "https://api.mfapi.in"),
		LogLevel:     getEnv("LOG_LEVEL", "info"),
		RLPerSecond:  getEnvInt("RL_PER_SECOND", 2),
		RLPerMinute:  getEnvInt("RL_PER_MINUTE", 50),
		RLPerHour:    getEnvInt("RL_PER_HOUR", 300),
		SyncCron:     getEnv("SYNC_CRON", "0 2 * * *"),
	}
}

func getEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func getEnvInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
