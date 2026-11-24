package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Addr            string
	DBPath          string
	DispatcharrURL  string
	DispatcharrUser string
	DispatcharrPass string
	SyncInterval    time.Duration
	ExcludeGenres   []string
	TMDBKey         string
	TMDBLanguage    string
}

func Load() (Config, error) {
	c := Config{
		Addr:            env("BINGARR_ADDR", ":8080"),
		DBPath:          env("BINGARR_DB", "/data/bingarr.db"),
		DispatcharrURL:  strings.TrimRight(os.Getenv("DISPATCHARR_URL"), "/"),
		DispatcharrUser: os.Getenv("DISPATCHARR_USER"),
		DispatcharrPass: os.Getenv("DISPATCHARR_PASSWORD"),
		TMDBKey:         os.Getenv("TMDB_API_KEY"),
		TMDBLanguage:    env("TMDB_LANGUAGE", "fr-FR"),
	}
	d, err := time.ParseDuration(env("BINGARR_SYNC_INTERVAL", "6h"))
	if err != nil {
		return c, fmt.Errorf("BINGARR_SYNC_INTERVAL: %w", err)
	}
	c.SyncInterval = d
	for _, g := range strings.Split(os.Getenv("BINGARR_EXCLUDE_GENRES"), ",") {
		if g = strings.TrimSpace(g); g != "" {
			c.ExcludeGenres = append(c.ExcludeGenres, strings.ToLower(g))
		}
	}
	return c, nil
}

func (c Config) DispatcharrEnabled() bool {
	return c.DispatcharrURL != "" && c.DispatcharrUser != "" && c.DispatcharrPass != ""
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
