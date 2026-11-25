// Package config lit les deux réglages techniques du conteneur. Tout le reste (source, TMDb, catégories, synchronisation)
// se règle dans l'administration et vit dans la base : aucune variable d'environnement n'est nécessaire.
package config

import "os"

type Config struct {
	Addr   string // adresse d'écoute (défaut :8080)
	DBPath string // base SQLite (défaut /data/kinoria.db)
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
