// Command server runs the Shared Notes web application.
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

	"github.com/atulcodes/Shared_Notes_App/internal/api"
	"github.com/atulcodes/Shared_Notes_App/internal/auth"
	"github.com/atulcodes/Shared_Notes_App/internal/collab"
	"github.com/atulcodes/Shared_Notes_App/internal/config"
	"github.com/atulcodes/Shared_Notes_App/internal/mail"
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

// newMailSender picks SMTP when configured, otherwise logs emails (dev only).
func newMailSender(c config.SMTPConfig, log *slog.Logger) mail.Sender {
	if c.Host == "" {
		log.Warn("SMTP_HOST not set: emails (including password reset links) will be written to the log, not sent")
		return mail.LogSender{Log: log}
	}
	return &mail.SMTPSender{Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password, From: c.From}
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

	srv := &api.Server{
		Store: st,
		Auth:  &auth.Service{Store: st, TTL: cfg.SessionTTL, SecureCookies: cfg.SecureCookies},
		Resetter: &auth.PasswordResetter{
			Store: st, Mail: newMailSender(cfg.SMTP, log), BaseURL: cfg.BaseURL, TTL: cfg.ResetTTL,
		},
		Collab:         collab.NewManager(st, cfg.MaxEditorsPerNote, log),
		Log:            log,
		Static:         web.Static(),
		AllowedOrigins: cfg.AllowedOrigins,
		TrustProxy:     cfg.TrustProxy,
		AuthRatePerMin: cfg.AuthRatePerMin,
		AdminEmails:    cfg.AdminEmails,
	}
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() { // periodic cleanup of expired sessions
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
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr)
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
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	}
	return nil
}
