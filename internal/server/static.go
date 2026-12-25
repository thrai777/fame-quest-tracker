package server

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The frontend build is copied into dist/ at Docker build time
// (see Dockerfile). A placeholder index.html is committed so
// local builds work without a frontend build; real build output
// is gitignored.
//
//go:embed all:dist
var distFS embed.FS

// staticHandler serves the embedded frontend. Unknown paths fall
// back to index.html (SPA routing). Hashed assets under /assets/
// are immutable; index.html is never cached so deploys take
// effect immediately.
func staticHandler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		if !fileExists(sub, strings.TrimPrefix(clean, "/")) &&
			(strings.HasPrefix(clean, "/api/") || strings.HasPrefix(clean, "/assets/")) {
			// Unknown API/asset paths are real 404s, not SPA routes.
			http.NotFound(w, r)
			return
		}
		if clean == "/" || !fileExists(sub, strings.TrimPrefix(clean, "/")) {
			w.Header().Set("Cache-Control", "no-cache")
			r.URL.Path = "/"
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func fileExists(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}
