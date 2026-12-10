// Command server runs the Shared Notes web application.
//
// This is the composition root: it loads config, builds the concrete
// implementations and injects them into the services and the HTTP server.
// Nothing else in the codebase constructs its own dependencies.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/admin"
	"github.com/atulcodes/Shared_Notes_App/internal/api"
	"github.com/atulcodes/Shared_Notes_App/internal/audit"
	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/collab"
	"github.com/atulcodes/Shared_Notes_App/internal/config"
	"github.com/atulcodes/Shared_Notes_App/internal/logging"
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/notes"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
	"github.com/atulcodes/Shared_Notes_App/web"
)

// version is the build's git commit, set at build time with
// -ldflags "-X main.version=…" (see Dockerfile); "dev" for local builds.
var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		fatal(slog.New(slog.NewJSONHandler(os.Stderr, nil)), err)
	}
	log, err := logging.New(os.Stdout, logging.Config{Level: cfg.LogLevel, Format: cfg.LogFormat})
	if err != nil {
		fatal(slog.New(slog.NewJSONHandler(os.Stderr, nil)), err)
	}
	if err := run(cfg, log); err != nil {
		fatal(log, err)
	}
}

func fatal(log *slog.Logger, err error) {
	log.Error("fatal", "err", err)
	os.Exit(1)
}

func run(cfg config.Config, log *slog.Logger) error {
	log.Info("starting", "version", version,
		"addr", cfg.Addr, "base_url", cfg.BaseURL, "log_level", cfg.LogLevel,
		"smtp", cfg.SMTP.Host != "", "max_editors_per_note", cfg.MaxEditorsPerNote,
		"admin_emails", len(cfg.AdminEmails), "trust_proxy", cfg.TrustProxy)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx, log); err != nil {
		return err
	}
	if err := st.PromoteAdmins(ctx, cfg.AdminEmails); err != nil {
		return err
	}
	lockLost, releaseLock, err := st.AcquireSingleton(ctx, func(m string) { log.Info(m) })
	if err != nil {
		return err
	}
	defer releaseLock()

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           newServer(cfg, st, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go cleanupLoop(ctx, st, cfg.UnactivatedTTL, log)
	return serve(ctx, httpSrv, lockLost, log)
}

// newServer wires services to their dependencies.
func newServer(cfg config.Config, st *store.Store, log *slog.Logger) *api.Server {
	live := collab.NewManager(st, cfg.MaxEditorsPerNote, log)
	auditor := audit.Logger{Log: log}
	mailer := newMailSender(cfg.SMTP, log)
	return &api.Server{
		Accounts:  &auth.Accounts{Store: st, Log: log},
		Usernames: &auth.UsernameChecker{Store: st, Log: log},
		Sessions:  &auth.Sessions{Store: st, TTL: cfg.SessionTTL, SecureCookies: cfg.SecureCookies},
		Resets: &auth.PasswordResetter{
			Store: st, Mail: mailer, Live: live, Audit: auditor, Log: log,
			BaseURL: cfg.BaseURL, TTL: cfg.ResetTTL,
		},
		Verifier: &auth.EmailVerifier{
			Store: st, Mail: mailer, Audit: auditor, Log: log, AdminEmails: cfg.AdminEmails,
			BaseURL: cfg.BaseURL, TTL: cfg.VerifyTTL,
		},
		Notes:  &notes.Service{Store: st, Live: live, Audit: auditor, Log: log},
		Admin:  &admin.Service{Store: st, Live: live, Audit: auditor},
		Live:   live,
		Health: st,
		Static: web.Static(),
		Log:    log,
		Options: api.Options{
			AllowedOrigins: cfg.AllowedOrigins,
			TrustProxy:     cfg.TrustProxy,
			AuthRatePerMin: cfg.AuthRatePerMin,
			Version:        version,
		},
	}
}

// newMailSender picks SMTP when configured, otherwise logs emails (dev only).
func newMailSender(c config.SMTPConfig, log *slog.Logger) mail.Sender {
	if c.Host == "" {
		log.Warn("SMTP_HOST not set: emails are not sent; their links are logged at debug level (development only)")
		return mail.LogSender{Log: log}
	}
	return &mail.SMTPSender{Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, From: c.From}
}

// cleanupLoop purges expired sessions and email tokens, and stale
// unactivated accounts, at startup and then hourly.
func cleanupLoop(ctx context.Context, st *store.Store, unactivatedTTL time.Duration, log *slog.Logger) {
	jobs := []struct {
		what string
		run  func(context.Context) (int64, error)
	}{
		{"expired sessions", st.DeleteExpiredSessions},
		{"expired password reset links", st.DeleteExpiredPasswordResets},
		{"expired email verification links", st.DeleteExpiredEmailVerifications},
		{"stale unactivated accounts", func(ctx context.Context) (int64, error) {
			return st.DeleteUnactivatedUsers(ctx, time.Now().Add(-unactivatedTTL))
		}},
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		for _, j := range jobs {
			n, err := j.run(ctx)
			switch {
			case err != nil && ctx.Err() == nil:
				log.Error("cleanup failed", "what", j.what, "err", err)
			case n > 0:
				log.Info("cleanup", "what", j.what, "deleted", n)
			default:
				log.Debug("cleanup", "what", j.what, "deleted", 0)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// serve runs the HTTP server until shutdown is requested or the instance
// lock is lost (then it exits so the orchestrator restarts the process).
func serve(ctx context.Context, httpSrv *http.Server, lockLost <-chan struct{}, log *slog.Logger) error {
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", httpSrv.Addr)
		errCh <- httpSrv.ListenAndServe()
	}()
	select {
	case <-lockLost:
		log.Error("lost the instance lock (database connection dropped); exiting so the orchestrator restarts us")
		httpSrv.Close()
		return errors.New("instance lock lost")
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	}
}
