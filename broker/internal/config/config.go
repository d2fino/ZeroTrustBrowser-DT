// broker/internal/config/config.go
package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

type Config struct {
	ListenAddr        string
	Namespace         string
	WarmLabelSelector string
	SessionTTL        time.Duration
	JWTSigningKey     []byte
	NekoHTTPPort      int
}

func Load() (*Config, error) {
	key := os.Getenv("JWT_SIGNING_KEY")
	if key == "" {
		return nil, errors.New("config: JWT_SIGNING_KEY is required")
	}

	ttlSeconds := 1800
	if v := os.Getenv("SESSION_TTL_SECONDS"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return nil, errors.New("config: SESSION_TTL_SECONDS must be an integer")
		}
		ttlSeconds = parsed
	}

	listenAddr := os.Getenv("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":8090"
	}

	namespace := os.Getenv("NAMESPACE")
	if namespace == "" {
		namespace = "zerotrust-rbi"
	}

	selector := os.Getenv("WARM_LABEL_SELECTOR")
	if selector == "" {
		selector = "app=neko,pool=warm"
	}

	nekoPort := 8080
	if v := os.Getenv("NEKO_HTTP_PORT"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return nil, errors.New("config: NEKO_HTTP_PORT must be an integer")
		}
		nekoPort = parsed
	}

	return &Config{
		ListenAddr:        listenAddr,
		Namespace:         namespace,
		WarmLabelSelector: selector,
		SessionTTL:        time.Duration(ttlSeconds) * time.Second,
		JWTSigningKey:     []byte(key),
		NekoHTTPPort:      nekoPort,
	}, nil
}
