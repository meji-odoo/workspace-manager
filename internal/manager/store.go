package manager

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	_ "github.com/mattn/go-sqlite3"
)

type Settings struct {
	Community, Enterprise, Upgrade, UpgradeUtil, Root, Python, Shell, Claude, Editor, Browser string
	// Modules is the default "Modules to install" of new workspaces, comma-separated.
	Base, Remote, PushRemote, DBHost, DBPort, DBUser, Theme, Modules string
	// BranchSuffix ends suggested branch names, such as your handle. Accent is a #rrggbb colour or
	// empty for the default gold; Background is one of backgrounds, shown at BackgroundStrength percent.
	// GitHubToken reads the review comments of the workspaces' pull requests. BackgroundFetch is how
	// often the base branches are fetched: empty for every 30 minutes, "off", or a number of minutes.
	BranchSuffix, Accent, Background, GitHubToken, BackgroundFetch string
	HTTPStart, GeventStart, TextSize, BackgroundStrength           int
	ClaudeArgs, OdooArgs                                           []string
}

type Repo struct {
	Name, Source, Remote, Base, Branch, Mode, Path string
	// Clone is true for a repository with its own .git (a shared clone), false for a linked worktree.
	Clone bool
}
type DatabaseProfile struct{ Host, Port, User string }

type Workspace struct {
	DatabaseProfile                                                       *DatabaseProfile
	ID, Name, Task, Base, Branch, Path, Python, Database, Modules, Prompt string
	DBMode, DBSource, PR, RunbotURL, TestTags, Status                     string
	HTTP, Gevent, Position                                                int
	Demo, DBManaged, Open, Pinned, Archived, AutoServer, AutoClaude       bool
	Repos                                                                 []Repo
	Args, Conversations                                                   []string
}
type State struct {
	Active                string
	Settings              Settings
	Workspaces, Templates []Workspace
}
type Manager struct {
	dir       string // the state folder: database, lock and background picture
	db        *sql.DB
	lock      *os.File
	mutation  sync.Mutex
	mu        sync.Mutex
	processes map[string]*process
	terminals map[string]*terminal
	// ports holds the HTTP and gevent ports of each running server, chosen when it started.
	ports map[string][2]int
	// sizes holds the last size the window gave each terminal, for a shell opened later under that key.
	sizes map[string]pty.Winsize
	// media serves the videos of self reviews to the window, from MediaAddress.
	media struct {
		once    sync.Once
		address string
		err     error
		server  *http.Server
	}
	// fetch is the state of the background fetch of the base branches.
	fetch struct {
		sync.Mutex
		last        time.Time
		report, err string
		running     bool
	}
	emit func(string, any)
}

func Defaults() Settings {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, "odoo")
	find := func(name string) string {
		p, _ := exec.LookPath(name)
		if p == "" {
			candidate := filepath.Join(home, ".local", "bin", name)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		return p
	}
	shell, _ := exec.LookPath("fish")
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/bash"
	}
	return Settings{Community: filepath.Join(base, "community"), Enterprise: filepath.Join(base, "enterprise"), Upgrade: filepath.Join(base, "upgrade"), UpgradeUtil: filepath.Join(base, "upgrade-util"), Root: filepath.Join(base, "odoo-git-worktrees"), Python: filepath.Join(base, "odoo-venv-3.12", "bin", "python"), Shell: shell, Claude: find("bwrap-claude.sh"), Editor: find("code"), Base: "19.0", HTTPStart: 8069, GeventStart: 8072, Theme: "dark", TextSize: 16, Background: "none", BackgroundStrength: 12}
}
func Open(dir string, emit func(string, any)) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "manager.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			lock.Close()
		}
	}()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("workspace state is already in use: %w", err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(dir, "workspace.sqlite")+"?_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS records (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY(kind,id)); PRAGMA user_version=1;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	m := &Manager{dir: dir, db: db, lock: lock, emit: emit, processes: map[string]*process{}, terminals: map[string]*terminal{}, ports: map[string][2]int{}, sizes: map[string]pty.Winsize{}}
	// Interrupted provisioning retains its journal and files for inspection.
	all, err := m.Snapshot()
	if err == nil {
		for _, w := range all.Workspaces {
			if w.Status == "creating" {
				w.Status = "Creation interrupted. Inspect the workspace before removing or importing it."
				err = m.save("workspace", w.ID, w)
				if err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	opened = true
	return m, nil
}
func (m *Manager) save(kind, id string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = m.db.Exec("INSERT INTO records VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data", kind, id, string(data))
	return err
}
func (m *Manager) read(kind, id string, out any) error {
	var data []byte
	if err := m.db.QueryRow("SELECT data FROM records WHERE kind=? AND id=?", kind, id).Scan(&data); err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
func (m *Manager) remove(kind, id string) error {
	_, err := m.db.Exec("DELETE FROM records WHERE kind=? AND id=?", kind, id)
	return err
}
func (m *Manager) Snapshot() (State, error) {
	s := State{Settings: Defaults(), Workspaces: []Workspace{}, Templates: []Workspace{}}
	rows, err := m.db.Query("SELECT kind,data FROM records ORDER BY rowid")
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var data []byte
		if err = rows.Scan(&kind, &data); err != nil {
			return s, err
		}
		switch kind {
		case "settings":
			err = json.Unmarshal(data, &s.Settings)
		case "active":
			err = json.Unmarshal(data, &s.Active)
		case "template", "workspace":
			var w Workspace
			err = json.Unmarshal(data, &w)
			if kind == "workspace" {
				if w.Status == "ready" {
					for _, r := range w.Repos {
						if _, check := os.Stat(filepath.Join(r.Path, ".git")); check != nil {
							w.Status = "Missing worktree: " + r.Path
							break
						}
					}
				}
				s.Workspaces = append(s.Workspaces, w)
			} else {
				s.Templates = append(s.Templates, w)
			}
		}
		if err != nil {
			return s, err
		}
	}
	return s, rows.Err()
}
func (m *Manager) settings() (Settings, error) {
	s := Defaults()
	err := m.read("settings", "default", &s)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}
func (m *Manager) workspace(id string) (Workspace, error) {
	var w Workspace
	err := m.read("workspace", id, &w)
	return w, err
}
func (m *Manager) SaveSettings(s Settings) error {
	for _, p := range []string{s.Root, s.Community, s.Enterprise, s.Upgrade, s.UpgradeUtil, s.Python, s.Shell, s.Claude, s.Editor, s.Browser} {
		if p != "" && (!filepath.IsAbs(p) || strings.ContainsAny(p, "\x00\r\n")) {
			return fmt.Errorf("expected an absolute path: %q", p)
		}
	}
	if s.Root == "" || s.Community == "" || s.Python == "" {
		return errors.New("worktree root, Community repository and Python are required")
	}
	if err := validateExtra(s.OdooArgs); err != nil {
		return err
	}
	var err error
	if s.Modules, err = cleanModules(s.Modules); err != nil {
		return err
	}
	if err = cleanAppearance(&s); err != nil {
		return err
	}
	if s.GitHubToken, err = cleanToken(s.GitHubToken); err != nil {
		return err
	}
	m.mutation.Lock()
	defer m.mutation.Unlock()
	return m.save("settings", "default", s)
}
func (m *Manager) Tab(id, name, action string, position int) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	switch action {
	case "focus":
		return m.save("active", "workspace", w.ID)
	case "open":
		if err := m.save("active", "workspace", w.ID); err != nil {
			return err
		}
		w.Open = true
		w.Archived = false
	case "close":
		w.Open = false
	case "archive":
		w.Archived = true
		w.Open = false
	case "pin":
		w.Pinned = !w.Pinned
	case "rename":
		if strings.TrimSpace(name) == "" {
			return errors.New("name is required")
		}
		w.Name = name
	case "move":
		w.Position = position
	default:
		return errors.New("unknown tab action")
	}
	return m.save("workspace", id, w)
}
func (m *Manager) Template(w Workspace, remove bool) error {
	if remove {
		return m.remove("template", w.ID)
	}
	if strings.TrimSpace(w.Name) == "" {
		return errors.New("template name is required")
	}
	if w.ID == "" {
		w.ID = newID()
	}
	w.Path = ""
	w.Database = ""
	w.HTTP = 0
	w.Gevent = 0
	w.Status = ""
	w.Conversations = nil
	w.DBManaged = false
	return m.save("template", w.ID, w)
}
func (m *Manager) event(name string, v any) {
	if m.emit != nil {
		m.emit(name, v)
	}
}
func (m *Manager) Shutdown() {
	m.stopServers()
	if m.media.server != nil {
		_ = m.media.server.Close()
	}
	m.mu.Lock()
	for _, p := range m.processes {
		p.stop()
	}
	for _, t := range m.terminals {
		t.stop()
	}
	m.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		done := len(m.processes)+len(m.terminals) == 0
		m.mu.Unlock()
		if done {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	m.db.Close()
	m.lock.Close()
}
