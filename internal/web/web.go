// Package web is musicboxd's front door on port 80 (DESIGN.md §4): it
// serves the UI's files, passes /api/ to the API, and sends phones on the
// setup hotspot to the UI when they probe for a captive portal (§8.2).
// It replaced Caddy (issue #40), which cost ~35 MB of RAM to do the same.
package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

// HotspotNet is the setup hotspot's subnet (NetworkManager's shared mode)
// and HotspotURL the UI's address on it.
var (
	_, HotspotNet, _ = net.ParseCIDR("10.42.0.0/24")
	HotspotURL       = "http://10.42.0.1/"
)

// probePaths are the URLs phones and computers fetch to detect a captive
// portal. Redirecting them makes the phone pop up the UI.
var probePaths = map[string]bool{
	"/generate_204": true, "/gen_204": true, // Android, ChromeOS
	"/hotspot-detect.html": true, "/library/test/success.html": true, // Apple
	"/ncsi.txt": true, "/connecttest.txt": true, "/redirect": true, // Windows
	"/success.txt": true, "/canonical.html": true, // Firefox, Ubuntu
	"/check_network_status.txt": true,
}

// Handler serves the UI from dir and api under /api/.
func Handler(dir string, api http.Handler) http.Handler {
	st := &static{dir: dir, gz: map[string]gzEntry{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/"):
			api.ServeHTTP(w, r) // never compressed: /api/events is a live stream
		case probePaths[r.URL.Path] && fromHotspot(r):
			http.Redirect(w, r, HotspotURL, http.StatusFound)
		default:
			st.ServeHTTP(w, r)
		}
	})
}

func fromHotspot(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && HotspotNet.Contains(ip)
}

type gzEntry struct {
	mod  time.Time
	size int64
	data []byte
}

type static struct {
	dir string
	mu  sync.Mutex
	gz  map[string]gzEntry // compressed copies, by path
}

func (s *static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		http.Error(w, "the web UI isn't installed", http.StatusInternalServerError)
		return
	}
	defer root.Close()

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f, fi, err := open(root, name)
	if err != nil {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r) // a stale page asking for an old bundle
			return
		}
		// Single-page app: every other path is the UI.
		name = "index.html"
		if f, fi, err = open(root, name); err != nil {
			http.Error(w, "the web UI isn't installed", http.StatusInternalServerError)
			return
		}
	}
	defer f.Close()

	h := w.Header()
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable") // names carry a hash
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")

	if compressible(ctype) && fi.Size() > 512 {
		h.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			if data, err := s.gzipped(name, f, fi); err == nil {
				h.Set("Content-Encoding", "gzip")
				http.ServeContent(w, r, name, fi.ModTime(), bytes.NewReader(data))
				return
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// open opens a regular file inside root; directories count as missing.
func open(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	if name == "" {
		return nil, nil, fs.ErrNotExist
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, fs.ErrNotExist
	}
	return f, fi, nil
}

// gzipped returns name compressed, from the cache while the file is
// unchanged. The UI is a handful of files, so they all fit.
func (s *static) gzipped(name string, f io.Reader, fi fs.FileInfo) ([]byte, error) {
	s.mu.Lock()
	e, ok := s.gz[name]
	s.mu.Unlock()
	if ok && e.mod.Equal(fi.ModTime()) && e.size == fi.Size() {
		return e.data, nil
	}
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if _, err := io.Copy(zw, f); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.gz[name] = gzEntry{mod: fi.ModTime(), size: fi.Size(), data: b.Bytes()}
	s.mu.Unlock()
	return b.Bytes(), nil
}

func compressible(ctype string) bool {
	ct, _, _ := strings.Cut(ctype, ";")
	return strings.HasPrefix(ct, "text/") || ct == "application/javascript" ||
		ct == "text/javascript" || ct == "application/json" || ct == "image/svg+xml"
}

// acceptsGzip reports whether the request accepts gzip (and doesn't rule it
// out with q=0).
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(enc), "gzip") || strings.TrimSpace(enc) == "*" {
			q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}
