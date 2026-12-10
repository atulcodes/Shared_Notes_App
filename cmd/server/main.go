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
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
	"github.com/atulcodes/Shared_Notes_App/internal/notes"
	"github.com/atulcodes/Shared_Notes_App/internal/store"
	"github.com/atulcodes/Shared_Notes_App/web"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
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
	go cleanupLoop(ctx, st, log)
	return serve(ctx, httpSrv, lockLost, log)
}

// newServer wires services to their dependencies.
func newServer(cfg config.Config, st *store.Store, log *slog.Logger) *api.Server {
	live := collab.NewManager(st, cfg.MaxEditorsPerNote)
	auditor := audit.Logger{Log: log}
	mailer := newMailSender(cfg.SMTP, log)
	return &api.Server{
		Accounts: &auth.Accounts{Store: st},
		Sessions: &auth.Sessions{Store: st, TTL: cfg.SessionTTL, SecureCookies: cfg.SecureCookies},
		Resets: &auth.PasswordResetter{
			Store: st, Mail: mailer, Live: live, Audit: auditor,
			BaseURL: cfg.BaseURL, TTL: cfg.ResetTTL,
		},
		Verifier: &auth.EmailVerifier{
			Store: st, Mail: mailer, Audit: auditor, AdminEmails: cfg.AdminEmails,
			BaseURL: cfg.BaseURL, TTL: cfg.VerifyTTL,
		},
		Notes:  &notes.Service{Store: st, Live: live, Audit: auditor},
		Admin:  &admin.Service{Store: st, Live: live, Audit: auditor},
		Live:   live,
		Health: st,
		Static: web.Static(),
		Log:    log,
		Options: api.Options{
			AllowedOrigins: cfg.AllowedOrigins,
			TrustProxy:     cfg.TrustProxy,
			AuthRatePerMin: cfg.AuthRatePerMin,
		},
	}
}

// newMailSender picks SMTP when configured, otherwise logs emails (dev only).
func newMailSender(c config.SMTPConfig, log *slog.Logger) mail.Sender {
	if c.Host == "" {
		log.Warn("SMTP_HOST not set: emails (including password reset links) will be written to the log, not sent")
		return mail.LogSender{Log: log}
	}
	return &mail.SMTPSender{Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, From: c.From}
}

// cleanupLoop purges expired sessions and email tokens hourly.
func cleanupLoop(ctx context.Context, st *store.Store, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := st.DeleteExpiredSessions(ctx); err != nil {
				log.Warn("session cleanup", "err", err)
			}
			if err := st.DeleteExpiredPasswordResets(ctx); err != nil {
				log.Warn("password reset cleanup", "err", err)
			}
			if err := st.DeleteExpiredEmailVerifications(ctx); err != nil {
				log.Warn("email verification cleanup", "err", err)
			}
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
