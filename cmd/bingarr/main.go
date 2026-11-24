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

	"bingarr/internal/api"
	"bingarr/internal/catalog"
	"bingarr/internal/config"
	"bingarr/internal/dispatcharr"
	"bingarr/internal/store"
	"bingarr/internal/tmdb"
	"bingarr/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("arrêt", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var syncer *catalog.Syncer
	if cfg.DispatcharrEnabled() {
		syncer = catalog.NewSyncer(dispatcharr.New(cfg.DispatcharrURL, cfg.DispatcharrUser, cfg.DispatcharrPass), st, cfg.ExcludeGenres)
		if cfg.TMDBKey != "" {
			tm := tmdb.New(cfg.TMDBKey, cfg.TMDBLanguage)
			syncer.OnSynced(func(ctx context.Context) { tm.Enrich(ctx, st) })
			go tm.TrendingLoop(ctx, st)
		} else {
			slog.Info("TMDB_API_KEY absente : pas d'enrichissement TMDb")
		}
		go syncer.Loop(ctx, cfg.SyncInterval)
	} else {
		slog.Warn("DISPATCHARR_URL/USER/PASSWORD absents : sync désactivée")
	}

	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.New(st, syncer, dist),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	slog.Info("Bingarr démarré", "addr", cfg.Addr, "db", cfg.DBPath)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
