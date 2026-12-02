package web

import "embed"

// Dist holds the built front end (npm run build).
//
//go:embed all:dist
var Dist embed.FS
