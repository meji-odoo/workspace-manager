package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
	Running      bool
	PID          int
	Started      time.Time
	HTTP, Gevent int // for the server: the ports it was started on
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
	file         *os.File
	conversation string // the Claude conversation it shows, if any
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
	if kind == "server" {
		if pid := m.serverPID(id); pid != 0 {
			p := m.ports[id]
			return ProcessStatus{Running: true, PID: pid, Started: m.terminals[serverKey(id)].started, HTTP: p[0], Gevent: p[1]}
		}
		return ProcessStatus{}
	}
	if p := m.processes[id+":"+kind]; p != nil {
		return ProcessStatus{Running: true, PID: p.cmd.Process.Pid, Started: p.started}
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

// cleanModules trims a comma-separated module list and rejects names Odoo could not install.
func cleanModules(list string) (string, error) {
	modules := []string{}
	for _, module := range strings.Split(list, ",") {
		module = strings.TrimSpace(module)
		if module == "" {
			continue
		}
		if !moduleName.MatchString(module) {
			return "", fmt.Errorf("invalid module name: %q", module)
		}
		modules = append(modules, module)
	}
	return strings.Join(modules, ","), nil
}

// demoFlag follows Odoo's defaults: up to saas-18.2 demo data is installed unless --without-demo is given;
// from saas-18.3 (so 19.0 and master) it is skipped unless --with-demo is given.
func demoFlag(base string, demo bool) string {
	version := strings.TrimPrefix(base, "saas-")
	majorText, minorText, _ := strings.Cut(version, ".")
	major, _ := strconv.Atoi(majorText)
	minor, _ := strconv.Atoi(minorText)
	optIn := base == "master" || major > 18 || major == 18 && minor >= 3
	switch {
	case optIn && demo:
		return "--with-demo"
	case optIn || demo:
		return ""
	case major == 18 && minor > 0:
		return "--without-demo=True"
	default:
		return "--without-demo=all"
	}
}

// venvEnv puts the workspace's virtual environment first on PATH, like sourcing its activate script.
func venvEnv(python string) []string {
	bin := filepath.Dir(python)
	return []string{"VIRTUAL_ENV=" + filepath.Dir(bin), "VIRTUAL_ENV_PROMPT=" + filepath.Base(filepath.Dir(bin)), "PATH=" + bin + ":" + os.Getenv("PATH")}
}

// databaseInitialized tells whether Odoo is already installed in the workspace database.
func databaseInitialized(s Settings, w Workspace) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := pg(ctx, withDB(s, w), "psql", "-XtAc", "select 1 from information_schema.tables where table_name = 'ir_module_module'", "--dbname="+w.Database)
	return err == nil && strings.TrimSpace(out) == "1"
}

func odooCommand(w Workspace, s Settings, action, value string) ([]string, error) {
	return odooCommandFor(w, s, action, value, false)
}

// odooCommandFor builds a command as short as a hand-typed one. It runs from the Community worktree,
// so paths are relative to it. Flags are only added when they differ from Odoo's defaults or are
// needed to keep workspaces apart. initialized says the database already has Odoo installed, so
// the server does not reinstall modules on every start.
func odooCommandFor(w Workspace, s Settings, action, value string, initialized bool) ([]string, error) {
	s = withDB(s, w)
	paths := []string{"addons"}
	for _, r := range w.Repos {
		if r.Name == "enterprise" {
			paths = append(paths, "../enterprise")
		}
	}
	major, _ := strconv.Atoi(strings.Split(strings.TrimPrefix(w.Base, "saas-"), ".")[0])
	portFlag := "--gevent-port"
	if major > 0 && major <= 15 {
		portFlag = "--longpolling-port"
	}
	args := []string{w.Python, "odoo-bin", "--addons-path=" + strings.Join(paths, ","), "-d", w.Database}
	if conf, err := os.ReadFile(filepath.Join(w.Path, "config", "odoo.conf")); err == nil && strings.TrimSpace(string(conf)) != "[options]" && strings.TrimSpace(string(conf)) != "" {
		args = append(args, "--config=../config/odoo.conf")
	}
	// Each workspace keeps its filestore and sessions next to its worktrees.
	args = append(args, "--data-dir=../data")
	if w.HTTP != 0 && w.HTTP != 8069 {
		args = append(args, "--http-port="+strconv.Itoa(w.HTTP))
	}
	if w.Gevent != 0 && w.Gevent != 8072 {
		args = append(args, portFlag+"="+strconv.Itoa(w.Gevent))
	}
	for _, p := range [][2]string{{"--db_host", s.DBHost}, {"--db_port", s.DBPort}, {"--db_user", s.DBUser}} {
		if p[1] != "" {
			args = append(args, p[0]+"="+p[1])
		}
	}
	if flag := demoFlag(w.Base, w.Demo); flag != "" {
		args = append(args, flag)
	}
	extra := append(append([]string{}, s.OdooArgs...), w.Args...)
	if err := validateExtra(extra); err != nil {
		return nil, err
	}
	args = append(args, extra...)
	for _, r := range w.Repos {
		if r.Name != "upgrade" || slices.ContainsFunc(extra, func(a string) bool { return strings.HasPrefix(a, "--upgrade-path") }) {
			continue
		}
		util, err := checkUpgradeUtil(s)
		if err != nil {
			return nil, err
		}
		args = append(args, "--upgrade-path="+filepath.Join(util, "src")+",../upgrade/migrations")
	}
	switch action {
	case "server":
		hasFlag := func(flag string) bool {
			return slices.ContainsFunc(extra, func(a string) bool { return a == flag || strings.HasPrefix(a, flag+"=") })
		}
		// Developer mode, and no request time limit so a breakpoint can wait, unless chosen in the extra options.
		if !hasFlag("--dev") {
			args = append(args, "--dev=all")
		}
		if !hasFlag("--limit-time-real") {
			args = append(args, "--limit-time-real=123456")
		}
		if !initialized {
			modules := w.Modules
			if modules == "" {
				modules = "base"
			}
			args = append(args, "-i", modules)
		} else if value != "" {
			// Modules to update as the server starts, after the code changed under them.
			modules, err := cleanModules(value)
			if err != nil {
				return nil, err
			}
			args = append(args, "-u", modules)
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
	if action == "server" {
		if w.HTTP, w.Gevent, err = choosePorts(s, w); err != nil {
			return nil, err
		}
	}
	return odooCommandFor(w, s, action, value, action == "server" && databaseInitialized(s, w))
}

// choosePorts picks the ports of a server when it starts: the preferred pair (8069 and 8072 by default,
// the first ports of Settings) when both are free, so the running workspace keeps one address;
// otherwise the workspace's own ports; otherwise the next free ones.
func choosePorts(s Settings, w Workspace) (int, int, error) {
	preferred := [2]int{s.HTTPStart, s.GeventStart}
	if preferred[0] == 0 {
		preferred[0] = 8069
	}
	if preferred[1] == 0 {
		preferred[1] = 8072
	}
	for _, pair := range [][2]int{preferred, {w.HTTP, w.Gevent}} {
		if pair[0] > 0 && pair[1] > 0 && pair[0] != pair[1] && available(pair[0]) && available(pair[1]) {
			return pair[0], pair[1], nil
		}
	}
	used := map[int]bool{}
	httpPort, err := allocate(0, preferred[0], used)
	if err != nil {
		return 0, 0, err
	}
	gevent, err := allocate(0, preferred[1], used)
	return httpPort, gevent, err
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
	if action == "server" {
		if w.HTTP, w.Gevent, err = choosePorts(s, w); err != nil {
			return err
		}
	}
	args, err := odooCommandFor(w, s, action, value, action == "server" && databaseInitialized(s, w))
	if err != nil {
		return err
	}
	if action == "shell" {
		return errors.New("use the terminal for Odoo Shell")
	}
	if err = ensureConfig(w); err != nil {
		return err
	}
	if action == "server" {
		return m.startServer(s, w, args)
	}
	kind := "job"
	m.mu.Lock()
	defer m.mu.Unlock()
	key := id + ":" + kind
	if m.serverPID(id) != 0 || m.processes[key] != nil {
		return errors.New("stop the current Odoo process before starting another in this workspace")
	}
	file, err := os.OpenFile(filepath.Join(w.Path, "logs", kind+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = filepath.Join(w.Path, "community")
	cmd.Env = append(os.Environ(), append([]string{"TERM=xterm-256color"}, venvEnv(w.Python)...)...)
	// A terminal of its own lets a breakpoint() or input() in a test be answered from the Server logs tab.
	// The PTY starts a new session, so the job leads its own process group, as stop() expects.
	pt, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: 30, Cols: 160}, &syscall.SysProcAttr{Setsid: true, Setctty: true, Pdeathsig: syscall.SIGTERM})
	if err != nil {
		file.Close()
		return err
	}
	t := &terminal{process: process{cmd: cmd, done: make(chan struct{}), started: time.Now()}, file: pt}
	m.processes[key] = &t.process
	m.terminals[key] = t
	m.event("terminal", TerminalEvent{Key: key, Data: []byte(fmt.Sprintf("\r\n\x1b[2m$ %s %s\x1b[0m\r\n", action, strings.Join(args[2:], " ")))})
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := pt.Read(buf)
			if n > 0 {
				chunk := append([]byte{}, buf[:n]...)
				_, _ = file.Write(chunk)
				m.event("terminal", TerminalEvent{Key: key, Data: chunk})
			}
			if err != nil {
				break
			}
		}
		err := cmd.Wait()
		file.Close()
		pt.Close()
		m.mu.Lock()
		delete(m.processes, key)
		delete(m.terminals, key)
		close(t.done)
		m.mu.Unlock()
		msg := fmt.Sprintf("%s finished in %s", action, time.Since(t.started).Round(time.Second))
		if err != nil {
			msg += " · " + err.Error()
		}
		m.event("terminal", TerminalEvent{Key: key, Data: []byte("\r\n\x1b[2m" + msg + "\x1b[0m\r\n")})
		m.event("log", LogEvent{ID: id, Kind: kind, Text: msg, Exited: true})
	}()
	return nil
}
func (m *Manager) Stop(id, kind string) error {
	if kind == "server" {
		return m.stopServer(id)
	}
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
	sessionFile := ""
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
		shell := s.Shell
		if shell == "" {
			shell = "/bin/bash"
		}
		args = []string{shell, "-i"}
		if filepath.Base(shell) == "fish" {
			args = append(args, "-C", `if test -f "$VIRTUAL_ENV/bin/activate.fish"; source "$VIRTUAL_ENV/bin/activate.fish"; end`)
		}
	case "postgres":
		args = append([]string{"psql", "-X", "--dbname=" + w.Database}, pgArgs(withDB(s, w))...)
	case "shell":
		if err = ensureConfig(w); err != nil {
			return info, err
		}
		dir = filepath.Join(w.Path, "community")
		args, err = odooCommand(w, s, "shell", "")
		if err != nil {
			return info, err
		}
	case "claude", "review":
		if s.Claude == "" {
			return info, errors.New("configure the Claude wrapper in Settings")
		}
		info.Conversation = target
		for _, arg := range s.ClaudeArgs {
			if arg == "--add-dir" || strings.HasPrefix(arg, "--add-dir=") || strings.Contains(arg, "dangerously-skip-permissions") {
				return info, errors.New("Claude arguments cannot expand workspace access or bypass permissions")
			}
		}
		// Claude starts in the workspace (the wrapper's ODOO_BASE) with the same access as a normal session:
		// the folder holding the Odoo clones. It includes their .git folders, which the worktrees' .git files
		// point to, so git works inside the sandbox.
		args = []string{s.Claude, "--add-dir", filepath.Dir(s.Community)}
		args = append(args, s.ClaudeArgs...)
		if kind == "review" {
			// The self review runs in a conversation of its own, beside the workspace's, and is not
			// listed with them. Reading and writing its review folder need no approval.
			args = append(args, "--allowedTools", "Read", "Grep", "Glob", "Write(./review/**)", "Edit(./review/**)",
				"Bash(git diff:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git merge-base:*)", "Bash(git status:*)")
			target = ""
		}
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
		if kind == "claude" && !slices.ContainsFunc(s.ClaudeArgs, func(a string) bool { return a == "--settings" || strings.HasPrefix(a, "--settings=") }) {
			// Claude tells which conversation it is in each time one starts, also after /resume or
			// /clear inside it, so the workspace follows the one you switched to.
			sessionFile = filepath.Join(w.Path, ".owm", "claude-"+strings.TrimPrefix(info.Key, id+":")+".json")
			if err = os.MkdirAll(filepath.Dir(sessionFile), 0700); err != nil {
				return info, err
			}
			args = append(args, "--settings", sessionHook)
			env = append(env, "OWM_SESSION_FILE="+sessionFile)
		}
		if prompt != "" {
			args = append(args, "--", prompt)
		}
		// Playwright keeps what it downloads (its ffmpeg, to record videos) where the sandbox can write.
		env = append(env, "ODOO_BASE="+w.Path, "PLAYWRIGHT_BROWSERS_PATH="+filepath.Join(w.Path, ".playwright"))
		// Without it, Claude asks on the first conversation whether the workspace may use the
		// CLAUDE.md imports from outside it. It is only a convenience: Claude asks if it fails.
		_ = allowClaudeImports(w.Path)
	default:
		return info, errors.New("unknown terminal kind")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	env = append(venvEnv(w.Python), env...)
	cmd.Env = append(os.Environ(), append([]string{"TERM=xterm-256color"}, env...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGHUP}
	pt, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 100})
	if err != nil {
		return info, err
	}
	t := &terminal{process: process{cmd: cmd, done: make(chan struct{})}, file: pt, conversation: info.Conversation}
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
	if sessionFile != "" {
		go m.followConversation(id, info.Key, sessionFile, t)
	}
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
		if id, ok := strings.CutSuffix(key, ":server"); ok {
			// The Odoo server tab is always shown, but its shell opens with Start Odoo and closes
			// on exit: typing there opens it again instead of going nowhere.
			var err error
			if t, err = m.serverShell(id); err != nil {
				return err
			}
		}
	}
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
	m.sizes[key] = pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
	t := m.terminals[key]
	m.mu.Unlock()
	if t == nil {
		return nil
	}
	if err := pty.Setsize(t.file, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}); err != nil {
		return err
	}
	// The kernel tells only the terminal's foreground process group about the new size. Programs
	// started in a session of their own, like Claude under `bwrap --new-session`, would keep the
	// size they started with, so every process of the terminal is told.
	for _, pid := range descendants(t.cmd.Process.Pid) {
		_ = syscall.Kill(pid, syscall.SIGWINCH)
	}
	return nil
}

// descendants lists the processes below pid, from /proc.
func descendants(pid int) []int {
	children := map[int][]int{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// The command name is in parentheses and may contain spaces: the parent PID follows the last ")".
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) < 2 {
			continue
		}
		if parent, err := strconv.Atoi(fields[1]); err == nil {
			children[parent] = append(children[parent], child)
		}
	}
	var result []int
	queue := []int{pid}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, c := range children[next] {
			result = append(result, c)
			queue = append(queue, c)
		}
	}
	return result
}
func (m *Manager) TerminalClose(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.terminals[key]; t != nil {
		t.stop()
	}
}
