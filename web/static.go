package webstatic

import "embed"

// all: includes web/dist/.gitkeep, so builds work before the frontend is built.
//
//go:embed all:dist
var FS embed.FS
