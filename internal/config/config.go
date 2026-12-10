// Package config loads runtime configuration from environment variables.
package config

import (
	"fmt"
	"net/mail"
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
	AdminEmails       []string // users who verify these emails are made admins (lower-case)

	BaseURL   string        // public URL of the app, used in emailed links
	ResetTTL  time.Duration // password reset link lifetime
	VerifyTTL time.Duration // email verification (activation) link lifetime
	// UnactivatedTTL: accounts that never verified their email (and own no
	// notes) are deleted after this, which frees their username.
	UnactivatedTTL time.Duration
	SMTP           SMTPConfig
	AllowedOrigins []string // extra origins allowed for WebSocket connections

	LogLevel  string // debug | info | warn | error
	LogFormat string // json | text
}

// SMTPConfig configures outgoing email. Empty Host means "don't send; log".
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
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
		BaseURL:           strings.TrimRight(env("APP_BASE_URL", "http://localhost:8080"), "/"),
		ResetTTL:          time.Duration(envInt("PASSWORD_RESET_TTL_MINUTES", 30)) * time.Minute,
		VerifyTTL:         time.Duration(envInt("EMAIL_VERIFY_TTL_HOURS", 24)) * time.Hour,
		UnactivatedTTL:    time.Duration(envInt("UNACTIVATED_ACCOUNT_TTL_DAYS", 7)) * 24 * time.Hour,
		LogLevel:          env("LOG_LEVEL", "info"),
		LogFormat:         env("LOG_FORMAT", "json"),
		SMTP: SMTPConfig{
			Host:     os.Getenv("SMTP_HOST"),
			Port:     envInt("SMTP_PORT", 587),
			Username: os.Getenv("SMTP_USERNAME"),
			Password: os.Getenv("SMTP_PASSWORD"),
			From:     env("MAIL_FROM", "Shared Notes <no-reply@localhost>"),
		},
	}
	if o := strings.TrimSpace(os.Getenv("ALLOWED_ORIGINS")); o != "" {
		c.AllowedOrigins = strings.Split(o, ",")
	}
	for _, e := range strings.Split(os.Getenv("ADMIN_EMAILS"), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			c.AdminEmails = append(c.AdminEmails, e)
		}
	}
	if u, err := url.Parse(c.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return c, fmt.Errorf("APP_BASE_URL must be an absolute http(s) URL")
	}
	if _, err := mail.ParseAddress(c.SMTP.From); err != nil {
		return c, fmt.Errorf("MAIL_FROM is not a valid address: %w", err)
	}
	if c.UnactivatedTTL < c.VerifyTTL {
		return c, fmt.Errorf("UNACTIVATED_ACCOUNT_TTL_DAYS must cover at least EMAIL_VERIFY_TTL_HOURS")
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
