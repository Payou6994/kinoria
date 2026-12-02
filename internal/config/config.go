// Package config reads the container's two technical settings. Everything else (source, TMDb, categories, sync)
// is set in the administration and lives in the database: no environment variable is needed.
package config

import "os"

type Config struct {
	Addr   string // listen address (default :8080)
	DBPath string // SQLite database (default /data/kinoria.db)
}

func Load() Config {
	return Config{
		Addr:   env("KINORIA_ADDR", ":8080"),
		DBPath: env("KINORIA_DB", "/data/kinoria.db"),
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
