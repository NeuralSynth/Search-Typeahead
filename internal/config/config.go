package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {

	//RedisConfiguration
	RedisNodes    []string
	RedisPoolSize int
	VirtualNodes  int

	//Server Configuration
	ServerADDR     string
	RequestTimeout time.Duration

	//Batch Writes Configuration
	BatchFlushSize     int
	BatchFlushInterval time.Duration

	//Cache Timing
	CacheTTL time.Duration

	//Ranking
	RankingMode string
	DecayLambda float64

	//Frontend configuration
	DebounceMS int
}

func Load() *Config {
	return &Config{
		RedisNodes:         getEnvSlice("REDIS_NODES", []string{"localhost:6379", "localhost:6380", "localhost:6381"}),
		RedisPoolSize:      getEnvInt("REDIS_POOL_SIZE", 10),
		VirtualNodes:       getEnvInt("VIRTUAL_NODES", 150),
		ServerADDR:         getEnv("SERVER_ADDR", ":8080"),
		RequestTimeout:     getEnvDuration("REQUEST_TIMEOUT", 2*time.Second),
		BatchFlushSize:     getEnvInt("BATCH_FLUSH_SIZE", 500),
		BatchFlushInterval: getEnvDuration("BATCH_FLUSH_INTERVAL", 10*time.Second),
		CacheTTL:           getEnvDuration("CACHE_TTL", 24*time.Hour),
		RankingMode:        getEnv("RANKING_MODE", "basic"),
		DecayLambda:        getEnvFloat("DECAY_LAMBDA", 0.01),
		DebounceMS:         getEnvInt("DEBOUNCE_MS", 250),
	}
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}

func getEnvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		log.Printf("invalid value for %s: %q, using default %d", key, value, fallback)
		return fallback
	}
	return parsed
}

func getEnvFloat(key string, fallback float64) float64 {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		log.Printf("Invalid value for %s: %q, using default %f", key, value, fallback)
		return fallback
	}
	return parsed
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		log.Printf("Invalid value for %s: %q, using default %s", key, value, fallback)
		return fallback
	}
	return duration
}

func getEnvSlice(key string, fallback []string) []string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	//Trims whitespaces which might be introduced due to string splitting
	parts := strings.Split(value, ",")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}
	return parts
}
