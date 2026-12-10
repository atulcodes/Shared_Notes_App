// Package config loads runtime configuration from environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr              string
	DatabaseURL       string
	DBMaxConns        int32
	SecureCookies     bool
	TrustProxy        bool // use X-Forwarded-For (set when behind a load balancer)
	SessionTTL        time.Duration
	MaxEditorsPerNote int
	AuthRatePerMin    int      // login/register attempts per minute per IP
	AdminEmails       []string // users with these emails are made admins (lower-case)
	AllowedOrigins    []string // extra origins allowed for WebSocket connections
}

func Load() (Config, error) {
	c := Config{
		Addr:              env("ADDR", ":8080"),
		DatabaseURL:       databaseURL(),
		DBMaxConns:        int32(envInt("DB_MAX_CONNS", 20)),
		SecureCookies:     env("SECURE_COOKIES", "false") == "true",
		TrustProxy:        env("TRUST_PROXY", "false") == "true",
		SessionTTL:        time.Duration(envInt("SESSION_TTL_HOURS", 24*14)) * time.Hour,
		MaxEditorsPerNote: envInt("MAX_EDITORS_PER_NOTE", 10),
		AuthRatePerMin:    envInt("AUTH_RATE_PER_MIN", 10),
	}
	if o := strings.TrimSpace(os.Getenv("ALLOWED_ORIGINS")); o != "" {
		c.AllowedOrigins = strings.Split(o, ",")
	}
	for _, e := range strings.Split(os.Getenv("ADMIN_EMAILS"), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			c.AdminEmails = append(c.AdminEmails, e)
		}
	}
	if c.MaxEditorsPerNote < 1 {
		return c, fmt.Errorf("MAX_EDITORS_PER_NOTE must be >= 1")
	}
	return c, nil
}

// databaseURL uses DATABASE_URL if set, otherwise builds one from DB_HOST,
// DB_PORT, DB_NAME, DB_USER, DB_PASSWORD, DB_SSLMODE (the shape in which AWS
// ECS injects an RDS-managed secret).
func databaseURL() string {
	if u := os.Getenv("DATABASE_URL"); u != "" {
		return u
	}
	host := os.Getenv("DB_HOST")
	if host == "" {
		return "postgres://notes:notes@localhost:5432/notes?sslmode=disable"
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(env("DB_USER", "notes"), os.Getenv("DB_PASSWORD")),
		Host:     host + ":" + env("DB_PORT", "5432"),
		Path:     "/" + env("DB_NAME", "notes"),
		RawQuery: "sslmode=" + env("DB_SSLMODE", "require"),
	}
	return u.String()
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
