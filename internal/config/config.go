package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	NatsURL         string
	MongoURI        string
	MongoDB         string
	RedisURL        string
	EncryptionKey   []byte
	LogLevel        string
	Brokers         []string
	OrdersPerSecond int
}

func Load() (Config, error) {
	c := Config{
		NatsURL:         env("NATS_URL", "nats://127.0.0.1:4262"),
		MongoURI:        os.Getenv("MONGO_URI"),
		MongoDB:         env("MONGO_DB", "trade_hub"),
		RedisURL:        os.Getenv("REDIS_URL"),
		LogLevel:        env("LOG_LEVEL", "info"),
		Brokers:         list(env("BROKERS", "angelone")),
		OrdersPerSecond: number(env("ORDERS_PER_SECOND", "10")),
	}
	var missing []string
	for name, value := range map[string]string{"MONGO_URI": c.MongoURI, "REDIS_URL": c.RedisURL} {
		if value == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return c, fmt.Errorf("missing env: %s", strings.Join(missing, ", "))
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv("ENCRYPTION_KEY"))
	if err != nil || len(key) != 32 {
		return c, fmt.Errorf("ENCRYPTION_KEY must be 32 bytes, base64 encoded")
	}
	c.EncryptionKey = key
	if c.OrdersPerSecond <= 0 || c.OrdersPerSecond > 1000 {
		return c, fmt.Errorf("ORDERS_PER_SECOND must be between 1 and 1000")
	}
	if len(c.Brokers) == 0 {
		return c, fmt.Errorf("BROKERS must list at least one broker")
	}
	return c, nil
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func list(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(strings.ToLower(part)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func number(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}
