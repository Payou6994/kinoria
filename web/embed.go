package web

import "embed"

// Dist contient le front compilé (npm run build).
//
//go:embed all:dist
var Dist embed.FS
