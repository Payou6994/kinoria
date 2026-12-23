package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"kinoria/internal/api"
	"kinoria/internal/app"
	"kinoria/internal/config"
	"kinoria/internal/store"
	"kinoria/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("shutdown", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Empty database: default settings, the rest happens in the administration (first-run wizard).
	a, err := app.New(ctx, st, app.Settings{TMDBLanguage: "fr-FR", SyncInterval: 6 * time.Hour})
	if err != nil {
		return err
	}
	if n, err := st.UserCount(ctx); err == nil && n == 0 {
		slog.Warn("no account: open the interface to create the administrator")
	}
	go a.Run(ctx)

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Start(ctx, st, a, dist),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    64 << 10, // address and headers of a request (1 MB by default)
		// Idle connections closed; no global write timeout: a movie stream lasts for hours.
		IdleTimeout: 2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	slog.Info("Kinoria started", "addr", cfg.Addr, "db", cfg.DBPath)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
