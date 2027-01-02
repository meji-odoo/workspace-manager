package manager

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"time"
)

// ReviewFiles serves the pictures and videos of a self review at /review-file/<workspace>/<name>, with
// range requests so videos can be played and seeked.
func (m *Manager) ReviewFiles() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/review-file/")
		id, name, found := strings.Cut(rest, "/")
		if !ok || !found || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		file, err := m.ReviewFile(id, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, file)
	})
}

// MediaAddress is where the window plays the videos of a self review from: a server on 127.0.0.1 that
// only answers paths under a random secret, as MediaAddress() + "/review-file/<workspace>/<name>".
// WebKitGTK's media player cannot stream from the app's own wails:// address, which shows pictures only.
func (m *Manager) MediaAddress() (string, error) {
	m.media.once.Do(func() {
		secret := make([]byte, 24)
		if _, m.media.err = rand.Read(secret); m.media.err != nil {
			return
		}
		var listener net.Listener
		if listener, m.media.err = net.Listen("tcp", "127.0.0.1:0"); m.media.err != nil {
			return
		}
		prefix := "/" + hex.EncodeToString(secret)
		m.media.server = &http.Server{Handler: http.StripPrefix(prefix, m.ReviewFiles()), ReadHeaderTimeout: 10 * time.Second}
		go m.media.server.Serve(listener) //nolint:errcheck // ends with Close at shutdown
		m.media.address = "http://" + listener.Addr().String() + prefix
	})
	return m.media.address, m.media.err
}
