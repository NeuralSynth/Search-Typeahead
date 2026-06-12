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

	//Database Configuration
	DBURL string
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
