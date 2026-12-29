package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// backgroundServer serves custom theme backgrounds (images and videos) over a
// loopback-only HTTP server. Videos need range requests and streaming, so a
// data: URL would be impractical; the unguessable token keeps other local
// pages from probing the folder.
type backgroundServer struct {
	ln      net.Listener
	srv     *http.Server
	baseURL string
}

func startBackgroundServer(dir string) (*backgroundServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		_ = ln.Close()
		return nil, err
	}
	token := hex.EncodeToString(raw[:])
	prefix := "/bg/" + token + "/"
	bs := &backgroundServer{ln: ln, baseURL: "http://" + ln.Addr().String() + "/bg/" + token + "/"}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		fname := strings.TrimPrefix(r.URL.Path, prefix)
		if fname == "" || filepath.Base(fname) != fname || strings.ContainsAny(fname, `/\`) {
			http.NotFound(w, r)
			return
		}
		mime := backgroundMime(filepath.Ext(fname))
		if mime == "" {
			http.NotFound(w, r)
			return
		}
		full := filepath.Join(dir, fname)
		st, err := os.Stat(full)
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// The app UI is rendered from an in-memory about:blank document (null
		// origin), so palette extraction draws these files into a canvas with
		// crossOrigin="anonymous". Without CORS the canvas gets tainted and
		// getImageData() fails, breaking image/video color adaptation.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		http.ServeFile(w, r, full)
	})
	bs.srv = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = bs.srv.Serve(ln) }()
	return bs, nil
}

// URL returns the streamable loopback URL for a stored background file.
func (b *backgroundServer) URL(fname string) string {
	if b == nil || b.baseURL == "" || fname == "" {
		return ""
	}
	return b.baseURL + url.PathEscape(fname)
}

func (b *backgroundServer) Close() error {
	if b == nil || b.srv == nil {
		return nil
	}
	return b.srv.Close()
}
