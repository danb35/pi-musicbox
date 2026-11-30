package api

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
)

// Static serves the built web UI from dir, falling back to index.html for
// paths that aren't files, so client-side routes work on reload. On the
// device Caddy does this; Static is for development (musicboxd -web).
func Static(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil || fi.IsDir() && p != "/" {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		fs.ServeHTTP(w, r)
	})
}
