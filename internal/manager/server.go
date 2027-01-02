package manager

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// The Odoo server runs inside an ordinary interactive shell opened in the Community worktree, as if
// the command had been typed there. Stopping Odoo leaves the shell open for other commands, and a
// breakpoint() or pdb prompt is answered by typing in that terminal.

func serverKey(id string) string { return id + ":server" }

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// commandLine quotes args for the user's shell so the typed command runs exactly as built.
func commandLine(shell string, args []string) string {
	fish := filepath.Base(shell) == "fish"
	quoted := make([]string, len(args))
	for i, a := range args {
		switch {
		case shellSafe.MatchString(a):
			quoted[i] = a
		case fish:
			quoted[i] = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(a) + "'"
		default:
			quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}

// shellCommand starts the configured shell interactively, with the workspace virtual environment active.
func shellCommand(s Settings, w Workspace, dir string) *exec.Cmd {
	shell := s.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	args := []string{"-i"}
	if filepath.Base(shell) == "fish" {
		args = append(args, "-C", `if test -f "$VIRTUAL_ENV/bin/activate.fish"; source "$VIRTUAL_ENV/bin/activate.fish"; end`)
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), append([]string{"TERM=xterm-256color"}, venvEnv(w.Python)...)...)
	return cmd
}

// foreground returns the process group in the foreground of the terminal, or 0.
func foreground(t *terminal) int {
	conn, err := t.file.SyscallConn()
	if err != nil {
		return 0
	}
	pgrp := 0
	_ = conn.Control(func(fd uintptr) {
		pgrp, err = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	})
	if err != nil {
		return 0
	}
	return pgrp
}

// serverPID is the process group of the command running in the server shell, or 0 at the prompt.
// Must be called with m.mu held.
func (m *Manager) serverPID(id string) int {
	t := m.terminals[serverKey(id)]
	if t == nil {
		return 0
	}
	if pg := foreground(t); pg > 0 && pg != t.cmd.Process.Pid {
		return pg
	}
	return 0
}

// openServerShell starts the shell behind the "Odoo server" tab. Must be called with m.mu held.
func (m *Manager) openServerShell(s Settings, w Workspace) (*terminal, error) {
	key := serverKey(w.ID)
	log, err := os.OpenFile(filepath.Join(w.Path, "logs", "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	cmd := shellCommand(s, w, filepath.Join(w.Path, "community"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGHUP}
	// The size of the panel that shows it, when the window already gave one.
	size, ok := m.sizes[key]
	if !ok {
		size = pty.Winsize{Rows: 30, Cols: 160}
	}
	pt, err := pty.StartWithSize(cmd, &size)
	if err != nil {
		log.Close()
		return nil, err
	}
	t := &terminal{process: process{cmd: cmd, done: make(chan struct{}), started: time.Now()}, file: pt}
	m.terminals[key] = t
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := pt.Read(buf)
			if n > 0 {
				chunk := append([]byte{}, buf[:n]...)
				_, _ = log.Write(chunk)
				m.event("terminal", TerminalEvent{Key: key, Data: chunk})
			}
			if err != nil {
				break
			}
		}
		_ = cmd.Wait()
		log.Close()
		pt.Close()
		m.mu.Lock()
		delete(m.terminals, key)
		close(t.done)
		m.mu.Unlock()
		m.event("terminal", TerminalEvent{Key: key, Data: []byte("\r\n\x1b[2m[shell closed: Start Odoo opens a new one]\x1b[0m\r\n")})
		m.event("log", LogEvent{ID: w.ID, Kind: "server", Text: "server shell closed", Exited: true})
	}()
	return t, nil
}

// serverShell returns the shell of the Odoo server tab, opening it when it is not running.
func (m *Manager) serverShell(id string) (*terminal, error) {
	w, err := m.workspace(id)
	if err != nil {
		return nil, err
	}
	if w.Status != "ready" {
		return nil, errors.New("workspace provisioning is incomplete")
	}
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.terminals[serverKey(id)]; t != nil {
		return t, nil
	}
	return m.openServerShell(s, w)
}

// startServer types the Odoo command into the server shell, opening the shell first if needed,
// and waits briefly for Odoo to take the foreground.
func (m *Manager) startServer(s Settings, w Workspace, args []string) error {
	m.mu.Lock()
	if m.processes[w.ID+":job"] != nil {
		m.mu.Unlock()
		return errors.New("stop the running test or module job first")
	}
	if m.serverPID(w.ID) != 0 {
		m.mu.Unlock()
		return errors.New("a command is already running in the Odoo server terminal. Stop it, or press Ctrl+C there")
	}
	if !available(w.HTTP) || !available(w.Gevent) {
		m.mu.Unlock()
		return errors.New("a workspace port is now occupied")
	}
	t := m.terminals[serverKey(w.ID)]
	if t == nil {
		var err error
		if t, err = m.openServerShell(s, w); err != nil {
			m.mu.Unlock()
			return err
		}
	}
	t.started = time.Now()
	m.ports[w.ID] = [2]int{w.HTTP, w.Gevent}
	// Typed as you would: ./odoo-bin, since the shell already has the virtual environment active.
	line := args
	if len(args) > 1 && args[1] == "odoo-bin" {
		line = append([]string{"./odoo-bin"}, args[2:]...)
	}
	// Ctrl+U clears anything half-typed at the prompt; the shell runs the line as if typed.
	_, err := io.WriteString(t.file, "\x15"+commandLine(t.cmd.Path, line)+"\r")
	m.mu.Unlock()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		running := m.serverPID(w.ID) != 0
		m.mu.Unlock()
		if running {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// stopServer interrupts Odoo like Ctrl+C, then escalates, and keeps the shell open.
func (m *Manager) stopServer(id string) error {
	signals := []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL}
	for _, sig := range signals {
		m.mu.Lock()
		pg := m.serverPID(id)
		m.mu.Unlock()
		if pg == 0 {
			return nil
		}
		_ = syscall.Kill(-pg, sig)
		for wait := time.Now().Add(3 * time.Second); time.Now().Before(wait); time.Sleep(50 * time.Millisecond) {
			m.mu.Lock()
			pg = m.serverPID(id)
			m.mu.Unlock()
			if pg == 0 {
				return nil
			}
		}
	}
	return errors.New("Odoo did not stop")
}

// stopServers ends every server before the app exits. Odoo treats SIGHUP as a restart request,
// so it must stop before its terminal closes. Must be called without m.mu held.
func (m *Manager) stopServers() {
	m.mu.Lock()
	var ids []string
	for key := range m.terminals {
		if id, ok := strings.CutSuffix(key, ":server"); ok {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.stopServer(id)
	}
}
