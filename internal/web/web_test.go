package web

import (
	"bufio"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func site(t *testing.T) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>Music Box</title>"+strings.Repeat(" ", 600)), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "app-1a2b.js"), []byte(strings.Repeat("console.log('hi');\n", 100)), 0o644)
	os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte("<svg/>"), 0o644)
	os.WriteFile(filepath.Join(t.TempDir(), "secret"), []byte("nope"), 0o644)
	return dir
}

// api stands in for the API: a JSON reply, and an SSE stream like /api/events.
var api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/events" {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: status\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"ok":true}`)
})

func get(h http.Handler, target string, hdr map[string]string, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", target, nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if remote != "" {
		r.RemoteAddr = remote
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStatic(t *testing.T) {
	h := Handler(site(t), api)

	w := get(h, "/", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Music Box") || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("/: %d %q %q", w.Code, w.Header().Get("Cache-Control"), w.Body.String()[:20])
	}
	// Single-page app routes and unknown paths get the UI.
	for _, p := range []string{"/settings", "/playlists/Christmas", "/no/such/thing", "/assets"} {
		if w := get(h, p, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Music Box") {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// A missing bundle is a 404, not the UI.
	if w := get(h, "/assets/old-9z9z.js", nil, ""); w.Code != 404 {
		t.Errorf("missing asset: %d", w.Code)
	}
	w = get(h, "/assets/app-1a2b.js", nil, "")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") ||
		!strings.Contains(w.Header().Get("Content-Type"), "javascript") || w.Header().Get("Content-Encoding") != "" {
		t.Errorf("asset: %d %v", w.Code, w.Header())
	}
	// Nothing outside the directory.
	for _, p := range []string{"/../secret", "/assets/../../secret", "/%2e%2e/secret"} {
		if w := get(h, p, nil, ""); strings.Contains(w.Body.String(), "nope") {
			t.Errorf("%s escaped the web directory", p)
		}
	}
	r := httptest.NewRequest("POST", "/", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", w.Code)
	}
}

func TestGzip(t *testing.T) {
	h := Handler(site(t), api)
	gz := map[string]string{"Accept-Encoding": "gzip, deflate, br"}

	w := get(h, "/assets/app-1a2b.js", gz, "")
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("not compressed: %v", w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if !strings.HasPrefix(string(b), "console.log") || len(b) != 1900 {
		t.Errorf("decompressed %d bytes", len(b))
	}
	// Small files and refusals stay plain.
	if w := get(h, "/favicon.svg", gz, ""); w.Header().Get("Content-Encoding") != "" {
		t.Error("compressed a tiny file")
	}
	if w := get(h, "/assets/app-1a2b.js", map[string]string{"Accept-Encoding": "gzip;q=0"}, ""); w.Header().Get("Content-Encoding") != "" {
		t.Error("compressed despite q=0")
	}
	// The API, JSON included, is never compressed.
	if w := get(h, "/api/status", gz, ""); w.Header().Get("Content-Encoding") != "" || w.Body.String() != `{"ok":true}` {
		t.Errorf("API: %v %q", w.Header(), w.Body.String())
	}
}

// The live stream must reach a browser that asks for gzip straight away
// (issue #40).
func TestEventsStreamImmediately(t *testing.T) {
	ts := httptest.NewServer(Handler(site(t), api))
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	tr := &http.Transport{DisableCompression: true}
	resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("stream compressed: %v", resp.Header)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "event: status\n" {
		t.Fatalf("first line %q, %v", line, err)
	}
}

func TestCaptivePortal(t *testing.T) {
	h := Handler(site(t), api)
	for _, p := range []string{"/generate_204", "/hotspot-detect.html", "/connecttest.txt"} {
		w := get(h, p, nil, "10.42.0.57:51234")
		if w.Code != http.StatusFound || w.Header().Get("Location") != "http://10.42.0.1/" {
			t.Errorf("hotspot %s: %d %q", p, w.Code, w.Header().Get("Location"))
		}
		// On the home network the same paths are just the UI.
		if w := get(h, p, nil, "192.168.1.20:51234"); w.Code != 200 {
			t.Errorf("home network %s: %d", p, w.Code)
		}
	}
	if w := get(h, "/", nil, "10.42.0.57:51234"); w.Code != 200 {
		t.Errorf("hotspot UI: %d", w.Code)
	}
}
