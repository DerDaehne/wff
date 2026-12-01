// Package webui serves the frontend build embedded in the binary, so one process serves both API and PWA.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var distFS embed.FS // a placeholder unless the frontend build is copied into dist first (nix build .#backend does)

// Handler serves the embedded build and answers index.html for other paths, which the SPA router resolves.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err) // dist/ is always embedded at compile time; this can't fail at runtime
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if len(path) > 0 && path[0] == '/' {
			path = path[1:]
		}
		if path == "" {
			path = "."
		}
		if info, err := fs.Stat(sub, path); err != nil || info.IsDir() {
			// A missing build asset gets a 404: index.html in its place shows up as a misleading MIME-type error.
			if strings.HasPrefix(path, "_app/") {
				http.NotFound(w, r)
				return
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}
