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
		slog.Error("arrêt", "err", err)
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

	a, err := app.New(ctx, st, app.Settings{
		XtreamURL: cfg.XtreamURL, XtreamUser: cfg.XtreamUser, XtreamPassword: cfg.XtreamPass,
		DispatcharrURL: cfg.DispatcharrURL, DispatcharrUser: cfg.DispatcharrUser, DispatcharrPassword: cfg.DispatcharrPass,
		TMDBKey: cfg.TMDBKey, TMDBLanguage: cfg.TMDBLanguage, SyncInterval: cfg.SyncInterval, ExcludeGenres: cfg.ExcludeGenres,
	})
	if err != nil {
		return err
	}
	if n, err := st.UserCount(ctx); err == nil && n == 0 {
		slog.Warn("aucun compte : ouvrez l'interface pour créer l'administrateur")
	}
	go a.Run(ctx)

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(st, a, dist),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	slog.Info("Kinoria démarré", "addr", cfg.Addr, "db", cfg.DBPath)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
