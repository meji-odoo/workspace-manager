package manager

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

type process struct {
	cmd     *exec.Cmd
	done    chan struct{}
	started time.Time
}
type ProcessStatus struct {
	Running bool
	PID     int
	Started time.Time
}

func (p *process) stop() {
	pid := p.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	go func() {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}()
}

type terminal struct {
	process
	file *os.File
}

func (t *terminal) stop() { t.process.stop(); _ = t.file.Close() }
func (m *Manager) active(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.processes {
		if strings.HasPrefix(key, id+":") {
			return true
		}
	}
	for key := range m.terminals {
		if strings.HasPrefix(key, id+":") {
			return true
		}
	}
	return false
}
func (m *Manager) ServerStatus(id, kind string) ProcessStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.processes[id+":"+kind]; p != nil {
		return ProcessStatus{true, p.cmd.Process.Pid, p.started}
	}
	return ProcessStatus{}
}
func validateExtra(args []string) error {
	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		switch flag {
		case "--dev", "--log-level", "--log-handler", "--workers", "--limit-time-real", "--limit-time-cpu", "--max-cron-threads", "--screenshots", "--screencasts", "--upgrade-path", "--load", "--db_maxconn":
			if !strings.Contains(arg, "=") || strings.ContainsAny(arg, "\x00\r\n") {
				return fmt.Errorf("use --option=value for %s", flag)
			}
		default:
			return fmt.Errorf("unsupported extra Odoo argument %q", arg)
		}
	}
	return nil
}

var moduleName = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

func odooCommand(w Workspace, s Settings, action, value string) ([]string, error) {
	s = withDB(s, w)
	community := filepath.Join(w.Path, "community")
	paths := []string{filepath.Join(community, "odoo", "addons"), filepath.Join(community, "addons")}
	for _, r := range w.Repos {
		if r.Name == "enterprise" {
			paths = append(paths, r.Path)
		}
	}
	major, _ := strconv.Atoi(strings.Split(strings.TrimPrefix(w.Base, "saas-"), ".")[0])
	portFlag := "--gevent-port"
	if major > 0 && major <= 15 {
		portFlag = "--longpolling-port"
	}
	args := []string{w.Python, filepath.Join(community, "odoo-bin"), "--config=" + filepath.Join(w.Path, "config", "odoo.conf"), "--database=" + w.Database, "--data-dir=" + filepath.Join(w.Path, "data"), "--addons-path=" + strings.Join(paths, ","), "--http-interface=127.0.0.1", "--http-port=" + strconv.Itoa(w.HTTP), portFlag + "=" + strconv.Itoa(w.Gevent), "--db-filter=^" + w.Database + "$"}
	for _, p := range [][2]string{{"--db_host", s.DBHost}, {"--db_port", s.DBPort}, {"--db_user", s.DBUser}} {
		if p[1] != "" {
			args = append(args, p[0]+"="+p[1])
		}
	}
	if !w.Demo {
		demo := "--without-demo=all"
		if w.Base == "master" || major >= 19 {
			demo = "--without-demo=True"
		}
		args = append(args, demo)
	}
	extra := append(append([]string{}, s.OdooArgs...), w.Args...)
	if err := validateExtra(extra); err != nil {
		return nil, err
	}
	args = append(args, extra...)
	switch action {
	case "server":
		modules := w.Modules
		if modules == "" && w.DBManaged && w.DBMode == "" {
			modules = "base,web"
		}
		if modules != "" {
			args = append(args, "--init="+modules)
		}
	case "test":
		if value == "" {
			return nil, errors.New("provide Odoo test tags")
		}
		args = append(args, "--test-enable", "--test-tags="+value, "--stop-after-init", "--no-http")
		modules := []string{}
		seen := map[string]bool{}
		for _, tag := range strings.Split(value, ",") {
			tag = strings.TrimSpace(tag)
			if strings.HasPrefix(tag, "-") {
				continue
			}
			_, spec, found := strings.Cut(tag, "/")
			if !found {
				continue
			}
			module, _, _ := strings.Cut(spec, ":")
			if moduleName.MatchString(module) && !seen[module] {
				seen[module] = true
				modules = append(modules, module)
			}
		}
		if len(modules) == 0 && w.Modules != "" {
			modules = strings.Split(w.Modules, ",")
		}
		if len(modules) > 0 {
			list := strings.Join(modules, ",")
			args = append(args, "--init="+list, "--update="+list)
		}
	case "install", "upgrade":
		if value == "" {
			return nil, errors.New("provide a comma-separated module list")
		}
		flag := "--init="
		if action == "upgrade" {
			flag = "--update="
		}
		args = append(args, flag+value, "--stop-after-init", "--no-http")
	case "shell":
		args = append([]string{args[0], args[1], "shell"}, args[2:]...)
		args = append(args, "--no-http")
	default:
		return nil, errors.New("unknown Odoo command")
	}
	return args, nil
}
func (m *Manager) Command(id, action, value string) ([]string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return nil, err
	}
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	return odooCommand(w, s, action, value)
}
func (m *Manager) Config(id, contents string, write bool) (string, error) {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(w.Path, "config", "odoo.conf")
	if write {
		if m.active(id) {
			return "", errors.New("close workspace processes before editing configuration")
		}
		lower := strings.ToLower(contents)
		for _, key := range []string{"db_password", "admin_passwd", "db_host", "db_port", "db_user", "db_name", "logfile", "pidfile", "http_enable"} {
			for _, line := range strings.Split(lower, "\n") {
				k, _, _ := strings.Cut(line, "=")
				if strings.TrimSpace(k) == key {
					return "", fmt.Errorf("%s must be managed outside this editor", key)
				}
			}
		}
		return contents, os.WriteFile(path, []byte(contents), 0600)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "[options]\n", nil
	}
	return string(data), err
}
func ensureConfig(w Workspace) error {
	file, err := os.OpenFile(filepath.Join(w.Path, "config", "odoo.conf"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString("[options]\n")
	return errors.Join(err, file.Close())
}

type LogEvent struct {
	ID, Kind, Text string
	Exited         bool
}
type eventWriter struct {
	m        *Manager
	id, kind string
}

func (e eventWriter) Write(p []byte) (int, error) {
	e.m.event("log", LogEvent{ID: e.id, Kind: e.kind, Text: string(bytes.ToValidUTF8(p, []byte("�")))})
	return len(p), nil
}
func (m *Manager) Start(id, action, value string) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	if w.Status != "ready" {
		return errors.New("workspace provisioning is incomplete")
	}
	s, err := m.settings()
	if err != nil {
		return err
	}
	args, err := odooCommand(w, s, action, value)
	if err != nil {
		return err
	}
	if action == "shell" {
		return errors.New("use the terminal for Odoo Shell")
	}
	if err = ensureConfig(w); err != nil {
		return err
	}
	kind := "job"
	if action == "server" {
		kind = "server"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := id + ":" + kind
	if m.processes[id+":server"] != nil || m.processes[id+":job"] != nil {
		return errors.New("stop the current Odoo process before starting another in this workspace")
	}
	if kind == "server" && (!available(w.HTTP) || !available(w.Gevent)) {
		return errors.New("a workspace port is now occupied")
	}
	file, err := os.OpenFile(filepath.Join(w.Path, "logs", kind+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = filepath.Join(w.Path, "community")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout = io.MultiWriter(file, eventWriter{m, id, kind})
	cmd.Stderr = cmd.Stdout
	if err = cmd.Start(); err != nil {
		file.Close()
		return err
	}
	p := &process{cmd: cmd, done: make(chan struct{}), started: time.Now()}
	m.processes[key] = p
	go func() {
		err := cmd.Wait()
		file.Close()
		m.mu.Lock()
		delete(m.processes, key)
		close(p.done)
		m.mu.Unlock()
		msg := fmt.Sprintf("%s finished in %s", action, time.Since(p.started).Round(time.Second))
		if err != nil {
			msg += " · " + err.Error()
		}
		m.event("log", LogEvent{ID: id, Kind: kind, Text: msg, Exited: true})
	}()
	return nil
}
func (m *Manager) Stop(id, kind string) error {
	m.mu.Lock()
	p := m.processes[id+":"+kind]
	if p != nil {
		p.stop()
	}
	m.mu.Unlock()
	if p != nil {
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			return errors.New("process did not stop")
		}
	}
	return nil
}
func (m *Manager) Log(id, kind string, clear bool) (string, error) {
	if kind != "server" && kind != "job" {
		return "", errors.New("invalid log type")
	}
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	path := filepath.Join(w.Path, "logs", kind+".log")
	if clear {
		if m.ServerStatus(id, kind).Running {
			return "", errors.New("stop the process before clearing its log")
		}
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return "", err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return "", err
	}
	if stat.Size() > 256*1024 {
		if _, err = f.Seek(-256*1024, io.SeekEnd); err != nil {
			return "", err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, 256*1024))
	return string(bytes.ToValidUTF8(data, []byte("�"))), err
}

type TerminalInfo struct{ Key, Kind, Conversation string }
type TerminalEvent struct {
	Key    string
	Data   []byte
	Exited bool
}

func (m *Manager) Terminal(id, kind, target, prompt string) (TerminalInfo, error) {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return TerminalInfo{}, err
	}
	s, err := m.settings()
	if err != nil {
		return TerminalInfo{}, err
	}
	if w.Status != "ready" {
		return TerminalInfo{}, errors.New("workspace provisioning is incomplete")
	}
	info := TerminalInfo{Key: id + ":" + newID(), Kind: kind}
	dir := w.Path
	var args, env []string
	switch kind {
	case "workspace", "community", "enterprise", "upgrade":
		if kind != "workspace" {
			found := false
			for _, r := range w.Repos {
				if r.Name == kind {
					dir = r.Path
					found = true
				}
			}
			if !found {
				return info, errors.New("repository is not in this workspace")
			}
		}
		bin := filepath.Dir(w.Python)
		shell := s.Shell
		if shell == "" {
			shell = "/bin/bash"
		}
		args = []string{shell, "-i"}
		env = append(env, "VIRTUAL_ENV="+filepath.Dir(bin), "PATH="+bin+":"+os.Getenv("PATH"))
		if filepath.Base(shell) == "fish" {
			args = append(args, "-C", `if test -f "$VIRTUAL_ENV/bin/activate.fish"; source "$VIRTUAL_ENV/bin/activate.fish"; end`)
		}
	case "postgres":
		args = append([]string{"psql", "-X", "--dbname=" + w.Database}, pgArgs(withDB(s, w))...)
	case "shell":
		if err = ensureConfig(w); err != nil {
			return info, err
		}
		args, err = odooCommand(w, s, "shell", "")
		if err != nil {
			return info, err
		}
	case "claude":
		if s.Claude == "" {
			return info, errors.New("configure the Claude wrapper in Settings")
		}
		info.Conversation = target
		for _, arg := range s.ClaudeArgs {
			if arg == "--add-dir" || strings.HasPrefix(arg, "--add-dir=") || strings.Contains(arg, "dangerously-skip-permissions") {
				return info, errors.New("Claude arguments cannot expand workspace access or bypass permissions")
			}
		}
		args = append([]string{s.Claude}, s.ClaudeArgs...)
		if target != "" {
			found := false
			for _, session := range w.Conversations {
				if target == session {
					found = true
				}
			}
			if !found {
				return info, errors.New("conversation does not belong to this workspace")
			}
			args = append(args, "--resume", target)
		} else {
			info.Conversation = newID()
			args = append(args, "--session-id", info.Conversation)
		}
		if prompt != "" {
			args = append(args, "--", prompt)
		}
		env = append(env, "ODOO_BASE="+w.Path)
	default:
		return info, errors.New("unknown terminal kind")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), append([]string{"TERM=xterm-256color"}, env...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGHUP}
	pt, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 100})
	if err != nil {
		return info, err
	}
	t := &terminal{process: process{cmd: cmd, done: make(chan struct{})}, file: pt}
	m.mu.Lock()
	m.terminals[info.Key] = t
	m.mu.Unlock()
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := pt.Read(buf)
			if n > 0 {
				m.event("terminal", TerminalEvent{Key: info.Key, Data: append([]byte{}, buf[:n]...)})
			}
			if err != nil {
				break
			}
		}
		_ = cmd.Wait()
		close(t.done)
		pt.Close()
		m.mu.Lock()
		delete(m.terminals, info.Key)
		m.mu.Unlock()
		m.event("terminal", TerminalEvent{Key: info.Key, Exited: true})
	}()
	if kind == "claude" && target == "" {
		w.Conversations = append(w.Conversations, info.Conversation)
		if err = m.save("workspace", id, w); err != nil {
			t.stop()
			return info, err
		}
	}
	return info, nil
}
func (m *Manager) TerminalInput(key, data string) error {
	m.mu.Lock()
	t := m.terminals[key]
	m.mu.Unlock()
	if t == nil {
		return errors.New("terminal has exited")
	}
	_, err := io.WriteString(t.file, data)
	return err
}
func (m *Manager) TerminalResize(key string, rows, cols int) error {
	if rows < 1 || rows > 1000 || cols < 1 || cols > 1000 {
		return errors.New("invalid terminal dimensions")
	}
	m.mu.Lock()
	t := m.terminals[key]
	m.mu.Unlock()
	if t == nil {
		return nil
	}
	return pty.Setsize(t.file, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}
func (m *Manager) TerminalClose(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.terminals[key]; t != nil {
		t.stop()
	}
}
