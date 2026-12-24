package manager

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Odoo's own login for a new database: the admin user gets the password "admin".
const adminLogin, adminPassword = "admin", "admin"

// debugModes are the values of Odoo's ?debug= parameter offered by Open Odoo.
var debugModes = map[string]bool{"": true, "1": true, "assets": true, "tests": true}

// odooSession logs in through /web/session/authenticate (a JSON route of every Odoo version, without CSRF)
// and returns the session id Odoo sets as its session_id cookie.
func odooSession(ctx context.Context, base, db, login, password string) (string, error) {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "call", "params": map[string]string{"db": db, "login": login, "password": password}})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/web/session/authenticate", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var reply struct {
		Result *struct {
			UID any `json:"uid"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
			Data    struct {
				Message string `json:"message"`
			} `json:"data"`
		} `json:"error"`
	}
	if err = json.NewDecoder(res.Body).Decode(&reply); err != nil {
		return "", fmt.Errorf("unexpected answer from Odoo (HTTP %d)", res.StatusCode)
	}
	if reply.Error != nil {
		message := reply.Error.Data.Message
		if message == "" {
			message = reply.Error.Message
		}
		return "", errors.New(message)
	}
	if reply.Result == nil || reply.Result.UID == nil || reply.Result.UID == false {
		return "", errors.New("Odoo refused the login")
	}
	for _, c := range res.Cookies() {
		if c.Name == "session_id" && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", errors.New("Odoo returned no session")
}

// handoff serves one link that gives the browser the session cookie, then redirects to target. Cookies are
// shared by every port of a host, so a cookie set by this server for localhost is the one Odoo reads.
// The link is random, works once and expires after a minute.
func handoff(session, target string) (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{listener}
	// localhost may resolve to ::1 first: answer there too when possible.
	if v6, err := net.Listen("tcp", fmt.Sprintf("[::1]:%d", port)); err == nil {
		listeners = append(listeners, v6)
	}
	token := make([]byte, 16)
	if _, err = rand.Read(token); err != nil {
		listener.Close()
		return "", err
	}
	path := "/" + hex.EncodeToString(token)
	var once sync.Once
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second}
	stop := func() { go server.Close() }
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served := false
		if r.URL.Path == path {
			once.Do(func() {
				served = true
				http.SetCookie(w, &http.Cookie{Name: "session_id", Value: session, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, target, http.StatusSeeOther)
			})
		}
		if !served {
			http.NotFound(w, r)
			return
		}
		stop()
	})
	for _, l := range listeners {
		go server.Serve(l)
	}
	time.AfterFunc(time.Minute, stop)
	return fmt.Sprintf("http://localhost:%d%s", port, path), nil
}

// odooPort is the HTTP port of the workspace's server: the one chosen when it started, else the saved one.
func (m *Manager) odooPort(w Workspace) int {
	if status := m.ServerStatus(w.ID, "server"); status.Running && status.HTTP != 0 {
		return status.HTTP
	}
	return w.HTTP
}

// OpenOdoo opens the workspace's Odoo in the browser, logged in as admin, with debug set to "", "1",
// "assets" or "tests". When admin cannot log in, the login page opens and the returned text says why.
func (m *Manager) OpenOdoo(id, debug string) (string, error) {
	if !debugModes[debug] {
		return "", errors.New("unknown debug mode")
	}
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	s, err := m.settings()
	if err != nil {
		return "", err
	}
	base := fmt.Sprintf("http://localhost:%d", m.odooPort(w))
	target := base + "/web"
	if debug != "" {
		target += "?debug=" + debug
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	note := ""
	url := target
	session, err := odooSession(ctx, base, w.Database, adminLogin, adminPassword)
	var refused *net.OpError
	switch {
	case errors.As(err, &refused):
		return "", fmt.Errorf("Odoo is not running on %s: start it first", strings.TrimPrefix(base, "http://"))
	case err != nil:
		note = "Could not log in as admin (" + err.Error() + "): opened the login page."
		url = base + "/web/login"
		if debug != "" {
			url += "?debug=" + debug
		}
	default:
		if url, err = handoff(session, target); err != nil {
			return "", err
		}
	}
	return note, openURL(s, url)
}

func openURL(s Settings, url string) error {
	op := s.Browser
	if op == "" {
		op = "xdg-open"
	}
	c := exec.Command(op, url)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
