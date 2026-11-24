package config

import (
	"os"
	"strings"
	"time"
)

// Config regroupe les réglages de démarrage. Dispatcharr, TMDb et la synchronisation se configurent
// dans l'administration ; leurs variables d'environnement ne servent qu'à amorcer une base vide.
type Config struct {
	Addr   string
	DBPath string

	DispatcharrURL  string
	DispatcharrUser string
	DispatcharrPass string
	TMDBKey         string
	TMDBLanguage    string
	SyncInterval    time.Duration
	ExcludeGenres   []string
}

func Load() Config {
	c := Config{
		Addr:            env("BINGARR_ADDR", ":8080"),
		DBPath:          env("BINGARR_DB", "/data/bingarr.db"),
		DispatcharrURL:  os.Getenv("DISPATCHARR_URL"),
		DispatcharrUser: os.Getenv("DISPATCHARR_USER"),
		DispatcharrPass: os.Getenv("DISPATCHARR_PASSWORD"),
		TMDBKey:         os.Getenv("TMDB_API_KEY"),
		TMDBLanguage:    env("TMDB_LANGUAGE", "fr-FR"),
		SyncInterval:    6 * time.Hour,
	}
	if d, err := time.ParseDuration(os.Getenv("BINGARR_SYNC_INTERVAL")); err == nil {
		c.SyncInterval = d
	}
	for _, g := range strings.Split(os.Getenv("BINGARR_EXCLUDE_GENRES"), ",") {
		if g = strings.TrimSpace(g); g != "" {
			c.ExcludeGenres = append(c.ExcludeGenres, g)
		}
	}
	return c
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
