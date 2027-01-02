package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}
func seedRepo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	runGit(t, path, "init", "-b", "19.0")
	runGit(t, path, "config", "user.name", "Test")
	runGit(t, path, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(path, "tracked"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, path, "add", "tracked")
	runGit(t, path, "commit", "-m", "initial")
	runGit(t, path, "remote", "add", "odoo", path)
	runGit(t, path, "update-ref", "refs/remotes/odoo/19.0", "HEAD")
}
func fixture(t *testing.T) (*Manager, Settings, string) {
	t.Helper()
	base := t.TempDir()
	// Claude's configuration and conversations stay in the test folder.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "claude"))
	s := Defaults()
	s.Community = filepath.Join(base, "community")
	s.Enterprise = filepath.Join(base, "enterprise")
	s.Root = filepath.Join(base, "worktrees")
	s.Python = "/bin/sh"
	s.Remote = ""
	seedRepo(t, s.Community)
	seedRepo(t, s.Enterprise)
	dir := filepath.Join(base, "state")
	m, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if m.db != nil {
			m.Shutdown()
		}
	})
	if err = m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	return m, s, dir
}
func createFixture(t *testing.T, m *Manager, branch string) Workspace {
	t.Helper()
	w, err := m.Create(Workspace{Name: branch, Base: "19.0", Branch: branch, DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "new"}, {Name: "enterprise", Mode: "detached"}}})
	if err != nil {
		t.Fatal(err)
	}
	return w
}
func TestIndependentWorktreesAndSafeRemoval(t *testing.T) {
	m, s, _ := fixture(t)
	a := createFixture(t, m, "task/a")
	b := createFixture(t, m, "task/b")
	if a.HTTP == b.HTTP || a.HTTP == b.Gevent || a.Gevent == b.HTTP || a.Gevent == b.Gevent {
		t.Fatal("overlapping assigned ports")
	}
	if runGit(t, a.Repos[0].Path, "branch", "--show-current") != "task/a" {
		t.Fatal("wrong task branch")
	}
	if runGit(t, a.Repos[1].Path, "branch", "--show-current") != "" {
		t.Fatal("Enterprise should be detached")
	}
	tracked := filepath.Join(a.Repos[0].Path, "tracked")
	if err := os.WriteFile(tracked, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(a.ID, false); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("dirty worktree removal: %v", err)
	}
	if got := runGit(t, s.Community, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	if err := m.Delete(b.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.Path); !os.IsNotExist(err) {
		t.Fatalf("workspace folder still exists: %v", err)
	}
	if _, err := os.Stat(b.Repos[0].Path); !os.IsNotExist(err) {
		t.Fatalf("removed worktree still exists: %v", err)
	}
	data, err := os.ReadFile(tracked)
	if err != nil || string(data) != "changed" {
		t.Fatalf("dirty workspace was altered: %s %v", data, err)
	}
}
func TestFailureRecoveryAndLocalBranch(t *testing.T) {
	m, s, dir := fixture(t)
	runGit(t, s.Community, "branch", "saved")
	w, err := m.Create(Workspace{Name: "Saved", Base: "19.0", Branch: "saved", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "local"}, {Name: "enterprise", Mode: "detached", Base: "missing"}}})
	if err == nil {
		t.Fatal("missing base accepted")
	}
	if runGit(t, w.Repos[0].Path, "branch", "--show-current") != "saved" {
		t.Fatal("local branch not checked out")
	}
	m.Shutdown()
	m.db = nil
	reopened, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Shutdown()
	found, err := reopened.workspace(w.ID)
	if err != nil || !strings.Contains(found.Status, "missing") {
		t.Fatalf("failure lost: %+v %v", found, err)
	}
	runGit(t, s.Enterprise, "branch", "missing")
	recovered, err := reopened.Retry(w.ID)
	if err != nil || recovered.Status != "ready" {
		t.Fatalf("retry: %+v %v", recovered, err)
	}
	if runGit(t, recovered.Repos[0].Path, "branch", "--show-current") != "saved" {
		t.Fatal("retry replaced an existing checkout")
	}
	if err = reopened.Delete(w.ID, false); err != nil {
		t.Fatal(err)
	}
	if runGit(t, s.Community, "branch", "--list", "saved") != "saved" {
		t.Fatal("local branch removed")
	}
}
func TestPortAndCommandValidation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if _, err := allocate(listener.Addr().(*net.TCPAddr).Port, 0, map[int]bool{}); err == nil {
		t.Fatal("occupied port allocated")
	}
	w := Workspace{Path: "/work/x", Base: "15.0", Python: "/env/bin/python", Database: "wm_x", HTTP: 8069, Gevent: 8073, Args: []string{"--dev=all"}}
	args, err := odooCommand(w, Settings{}, "test", "/point_of_sale:TestPOS")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"--longpolling-port=8073", "--stop-after-init", "--test-tags=/point_of_sale:TestPOS", "--without-demo=all"} {
		if !strings.Contains(strings.Join(args, " "), required) {
			t.Fatalf("missing %s: %v", required, args)
		}
	}
	if !dbPattern.MatchString(databaseName("🙂 Some task", newID())) {
		t.Fatal("invalid generated database")
	}
	if err = validateExtra([]string{"--database=wrong"}); err == nil {
		t.Fatal("database override accepted")
	}
}
func TestProcessIsolation(t *testing.T) {
	m, _, _ := fixture(t)
	a := createFixture(t, m, "server-a")
	b := createFixture(t, m, "server-b")
	for _, w := range []Workspace{a, b} {
		if err := os.WriteFile(filepath.Join(w.Path, "community", "odoo-bin"), []byte("#!/bin/sh\nwhile true; do sleep 1; done\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := m.Start(w.ID, "server", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Stop(a.ID, "server"); err != nil {
		t.Fatal(err)
	}
	if m.ServerStatus(a.ID, "server").Running || !m.ServerStatus(b.ID, "server").Running {
		t.Fatal("processes were not isolated")
	}
	if err := m.Start(a.ID, "server", ""); err != nil {
		t.Fatalf("immediate restart: %v", err)
	}
}
func TestServerCommandIsAsShortAsAHandTypedOne(t *testing.T) {
	w := Workspace{Path: t.TempDir(), Base: "master", Python: "/env/bin/python", Database: "demo", HTTP: 8069, Gevent: 8072, Demo: true,
		Modules: "pos_urban_piper", Repos: []Repo{{Name: "community"}, {Name: "enterprise"}}}
	want := []string{"/env/bin/python", "odoo-bin", "--addons-path=addons,../enterprise", "-d", "demo", "--data-dir=../data", "--with-demo", "--dev=all", "--limit-time-real=123456"}
	args, err := odooCommandFor(w, Settings{}, "server", "", true)
	if err != nil || !slices.Equal(args, want) {
		t.Fatalf("got %v %v", args, err)
	}
	// A database without Odoo installs the workspace modules on its first start.
	args, _ = odooCommandFor(w, Settings{}, "server", "", false)
	if !slices.Equal(args, append(want, "-i", "pos_urban_piper")) {
		t.Fatalf("first start: %v", args)
	}
	if got := commandLine("/usr/bin/fish", append([]string{"./odoo-bin"}, args[2:]...)); got != "./odoo-bin --addons-path=addons,../enterprise -d demo --data-dir=../data --with-demo --dev=all --limit-time-real=123456 -i pos_urban_piper" {
		t.Fatalf("typed line %q", got)
	}
}

func TestServerRunsWithDevAll(t *testing.T) {
	w := Workspace{Path: "/work/x", Base: "19.0", Python: "/env/bin/python", Database: "wm_x", HTTP: 8069, Gevent: 8072}
	args, err := odooCommand(w, Settings{}, "server", "")
	if err != nil || !slices.Contains(args, "--dev=all") {
		t.Fatalf("missing --dev=all: %v %v", args, err)
	}
	if args, _ = odooCommand(w, Settings{}, "test", "/point_of_sale"); slices.Contains(args, "--dev=all") {
		t.Fatal("--dev=all added to a test run")
	}
	w.Args = []string{"--dev=xml"}
	if args, _ = odooCommand(w, Settings{}, "server", ""); slices.Contains(args, "--dev=all") || !slices.Contains(args, "--dev=xml") {
		t.Fatalf("custom --dev not respected: %v", args)
	}
}

func TestDemoFlagFollowsOdooDefaults(t *testing.T) {
	for _, c := range []struct {
		base string
		demo bool
		want string
	}{
		{"17.0", true, ""}, {"17.0", false, "--without-demo=all"},
		{"18.0", true, ""}, {"18.0", false, "--without-demo=all"},
		{"saas-18.2", true, ""}, {"saas-18.2", false, "--without-demo=True"},
		{"saas-18.3", true, "--with-demo"}, {"saas-18.3", false, ""},
		{"19.0", true, "--with-demo"}, {"19.0", false, ""},
		{"master", true, "--with-demo"}, {"master", false, ""},
	} {
		if got := demoFlag(c.base, c.demo); got != c.want {
			t.Errorf("demoFlag(%q, %v) = %q, want %q", c.base, c.demo, got, c.want)
		}
	}
}

func waitForLog(t *testing.T, path, want string) string {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), want) {
			return string(data)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q never appeared in %q", want, data)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestServerRunsInAShellInCommunity(t *testing.T) {
	shells := []string{"/bin/sh"}
	if fish, err := exec.LookPath("fish"); err == nil {
		shells = append(shells, fish)
	}
	for _, shell := range shells {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			m, s, _ := fixture(t)
			s.Shell = shell
			if err := m.SaveSettings(s); err != nil {
				t.Fatal(err)
			}
			w := createFixture(t, m, "interactive")
			script := "#!/bin/sh\n[ -t 0 ] && echo IS_TTY; echo \"VENV=$VIRTUAL_ENV\"; echo \"PWD=$(pwd)\"; read answer; echo \"GOT:$answer\"; while true; do sleep 1; done\n"
			if err := os.WriteFile(filepath.Join(w.Path, "community", "odoo-bin"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := m.Start(w.ID, "server", ""); err != nil {
				t.Fatal(err)
			}
			defer m.Shutdown()
			if status := m.ServerStatus(w.ID, "server"); !status.Running || status.HTTP == 0 || status.Gevent == 0 {
				t.Fatalf("server not reported as running on its ports: %+v", status)
			}
			logPath := filepath.Join(w.Path, "logs", "server.log")
			waitForLog(t, logPath, "VENV=/")
			if err := m.TerminalInput(serverKey(w.ID), "continue\r"); err != nil {
				t.Fatal(err)
			}
			data := waitForLog(t, logPath, "GOT:continue")
			if !strings.Contains(data, "IS_TTY") || !strings.Contains(data, "PWD="+filepath.Join(w.Path, "community")) {
				t.Fatalf("server is not running in a terminal in Community: %q", data)
			}
			if err := m.Stop(w.ID, "server"); err != nil || m.ServerStatus(w.ID, "server").Running {
				t.Fatalf("stop: %v", err)
			}
			// The shell stays open after Odoo stops, so other commands can be typed.
			if err := m.TerminalInput(serverKey(w.ID), "echo STILL_HERE\r"); err != nil {
				t.Fatalf("shell closed with the server: %v", err)
			}
			waitForLog(t, logPath, "STILL_HERE\r\n")
			if err := m.Start(w.ID, "server", ""); err != nil || !m.ServerStatus(w.ID, "server").Running {
				t.Fatalf("restart in the same shell: %v", err)
			}
		})
	}
}

func TestTypingInTheServerTabOpensItsShell(t *testing.T) {
	m, s, _ := fixture(t)
	s.Shell = "/bin/sh"
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w := createFixture(t, m, "server-shell")
	defer m.Shutdown()
	logPath := filepath.Join(w.Path, "logs", "server.log")
	// The window sizes the panel before Odoo ever started: the shell opens at that size.
	if err := m.TerminalResize(serverKey(w.ID), 41, 133); err != nil {
		t.Fatal(err)
	}
	if err := m.TerminalInput(serverKey(w.ID), "stty size; echo FIRST\r"); err != nil {
		t.Fatalf("typing before Odoo started: %v", err)
	}
	waitForLog(t, logPath, "41 133")
	waitForLog(t, logPath, "FIRST\r\n")
	// After exit, typing opens a new shell.
	if err := m.TerminalInput(serverKey(w.ID), "exit\r"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		open := m.terminals[serverKey(w.ID)] != nil
		m.mu.Unlock()
		if !open {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the shell did not close")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := m.TerminalInput(serverKey(w.ID), "echo AGAIN\r"); err != nil {
		t.Fatalf("typing after exit: %v", err)
	}
	waitForLog(t, logPath, "AGAIN\r\n")
	if err := m.TerminalInput("nope:server", "x"); err == nil {
		t.Fatal("typed into an unknown workspace")
	}
}

func TestRemoveStopsEverythingAndDeletesTheFolder(t *testing.T) {
	m, s, _ := fixture(t)
	w := createFixture(t, m, "task/remove")
	if err := os.WriteFile(filepath.Join(w.Path, "community", "odoo-bin"), []byte("#!/bin/sh\nwhile true; do sleep 1; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(w.ID, "server", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Terminal(w.ID, "workspace", "", ""); err != nil {
		t.Fatal(err)
	}
	// The odoo-bin written above is an uncommitted change: it needs force.
	if err := m.Delete(w.ID, false); err == nil || !strings.Contains(err.Error(), "community has uncommitted changes") {
		t.Fatalf("expected unsaved work, got %v", err)
	}
	if !m.ServerStatus(w.ID, "server").Running {
		t.Fatal("a refused removal stopped the server")
	}
	if err := m.Delete(w.ID, true); err != nil {
		t.Fatal(err)
	}
	if m.active(w.ID) {
		t.Fatal("processes still running")
	}
	if _, err := os.Stat(w.Path); !os.IsNotExist(err) {
		t.Fatalf("folder kept: %v", err)
	}
	if strings.Contains(runGit(t, s.Community, "worktree", "list"), w.Path) {
		t.Fatal("worktree still registered")
	}
}

func TestResizeReachesProgramsInTheirOwnSession(t *testing.T) {
	m, s, _ := fixture(t)
	s.Shell = "/bin/sh"
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w := createFixture(t, m, "resize")
	info, err := m.Terminal(w.ID, "workspace", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.TerminalClose(info.Key)
	out := filepath.Join(t.TempDir(), "size")
	// Like bwrap --new-session: a child (not a group leader, so setsid does not fork away) starts
	// a new session and reports the terminal size it sees on SIGWINCH.
	script := "sh -c 'setsid sh -c \"trap \\\"stty size > " + out + "\\\" WINCH; while :; do sleep 0.1; done\"; wait' < /dev/tty &\r"
	if err = m.TerminalInput(info.Key, script); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	if err = m.TerminalResize(info.Key, 50, 180); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(out)
		if strings.TrimSpace(string(data)) == "50 180" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("detached program did not see the new size: %q", data)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestClaudeGetsTheFolderOfTheOdooClones(t *testing.T) {
	m, s, _ := fixture(t)
	record := filepath.Join(t.TempDir(), "args")
	wrapper := filepath.Join(t.TempDir(), "claude-wrapper")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+record+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s.Claude = wrapper
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w := createFixture(t, m, "claude-git")
	if _, err := m.Terminal(w.ID, "claude", "", "hello"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for len(data) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		data, _ = os.ReadFile(record)
	}
	got := string(data)
	if !strings.HasPrefix(got, "--add-dir\n"+filepath.Dir(s.Community)+"\n") {
		t.Fatalf("missing --add-dir %s in %q", filepath.Dir(s.Community), got)
	}
}

func TestClaudeImportsAreAllowedAndConversationsCanBeDeleted(t *testing.T) {
	m, s, _ := fixture(t)
	s.Claude = filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(s.Claude, []byte("#!/bin/sh\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".claude.json")
	if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"userID":"x","projects":{"/other":{"allowedTools":["Bash"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	w := createFixture(t, m, "claude-delete")
	info, err := m.Terminal(w.ID, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		UserID   string
		Projects map[string]map[string]any
	}
	data, _ := os.ReadFile(config)
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.UserID != "x" || saved.Projects["/other"]["allowedTools"] == nil {
		t.Fatalf("other settings lost: %s", data)
	}
	if saved.Projects[w.Path]["hasClaudeMdExternalIncludesApproved"] != true {
		t.Fatalf("imports not allowed: %s", data)
	}
	// An open conversation cannot be deleted.
	if err = m.DeleteConversation(w.ID, info.Conversation); err == nil {
		t.Fatal("deleted an open conversation")
	}
	m.TerminalClose(info.Key)
	transcripts := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", nonAlphanumeric.ReplaceAllString(w.Path, "-"))
	if err = os.MkdirAll(filepath.Join(transcripts, info.Conversation), 0700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(transcripts, info.Conversation+".jsonl")
	if err = os.WriteFile(transcript, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for err = m.DeleteConversation(w.ID, info.Conversation); err != nil && time.Now().Before(deadline); err = m.DeleteConversation(w.ID, info.Conversation) {
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(transcript); !os.IsNotExist(err) {
		t.Fatalf("transcript kept: %v", err)
	}
	if _, err = os.Stat(filepath.Join(transcripts, info.Conversation)); !os.IsNotExist(err) {
		t.Fatalf("tool results kept: %v", err)
	}
	if got, _ := m.workspace(w.ID); len(got.Conversations) != 0 {
		t.Fatalf("conversation still listed: %v", got.Conversations)
	}
	if err = m.DeleteConversation(w.ID, info.Conversation); err == nil {
		t.Fatal("deleted a conversation twice")
	}
}

func TestWorkspacesHaveTheirOwnGitAndShareBranchNames(t *testing.T) {
	m, s, _ := fixture(t)
	runGit(t, s.Community, "remote", "set-url", "--push", "odoo", "git@example.invalid:me/odoo.git")
	runGit(t, s.Community, "branch", "task-x")
	runGit(t, s.Community, "config", "branch.task-x.remote", "odoo")
	runGit(t, s.Community, "config", "branch.task-x.merge", "refs/heads/19.0")
	// Two workspaces on the base branch 19.0, which the main clone also has checked out.
	a, err := m.Create(Workspace{Name: "A", Base: "19.0", DBMode: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create(Workspace{Name: "B", Base: "19.0", DBMode: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []Workspace{a, b} {
		c := w.Repos[0]
		if !c.Clone || !isClone(c.Path) {
			t.Fatalf("%s is not a clone", c.Path)
		}
		if got := runGit(t, c.Path, "branch", "--show-current"); got != "19.0" {
			t.Fatalf("checked out %q", got)
		}
		if got := runGit(t, c.Path, "branch", "--format=%(refname:short)"); got != "19.0" {
			t.Fatalf("unexpected local branches %q", got)
		}
		if got := runGit(t, c.Path, "remote", "get-url", "--push", "odoo"); got != "git@example.invalid:me/odoo.git" {
			t.Fatalf("push URL not copied: %q", got)
		}
	}
	// A local branch of the main clone keeps its upstream.
	w, err := m.Create(Workspace{Name: "X", Base: "19.0", Branch: "task-x", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "local"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, w.Repos[0].Path, "rev-parse", "--abbrev-ref", "task-x@{upstream}"); got != "odoo/19.0" {
		t.Fatalf("upstream %q", got)
	}
	// The branch the main clone has checked out (19.0, no upstream there) does not track "local".
	if out, err := git(context.Background(), a.Repos[0].Path, "rev-parse", "--abbrev-ref", "19.0@{upstream}"); err == nil && strings.TrimSpace(out) == "local/19.0" {
		t.Fatal("base branch tracks the main clone")
	}
	// A commit made only in the workspace is unsaved work.
	runGit(t, w.Repos[0].Path, "config", "user.email", "test@example.invalid")
	runGit(t, w.Repos[0].Path, "config", "user.name", "Test")
	runGit(t, w.Repos[0].Path, "commit", "--allow-empty", "-m", "only here")
	if err = m.Delete(w.ID, false); err == nil || !strings.Contains(err.Error(), "not pushed") {
		t.Fatalf("expected unpushed work, got %v", err)
	}
	// Once the main clone has it, removal goes through.
	runGit(t, s.Community, "fetch", w.Repos[0].Path, "task-x:task-x")
	if err = m.Delete(w.ID, false); err != nil {
		t.Fatal(err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestServerPrefersTheFirstPortsWhenFree(t *testing.T) {
	preferredHTTP, preferredGevent, ownHTTP, ownGevent := freePort(t), freePort(t), freePort(t), freePort(t)
	s := Settings{HTTPStart: preferredHTTP, GeventStart: preferredGevent}
	w := Workspace{HTTP: ownHTTP, Gevent: ownGevent}
	if h, g, err := choosePorts(s, w); err != nil || h != preferredHTTP || g != preferredGevent {
		t.Fatalf("free preferred ports not used: %d %d %v", h, g, err)
	}
	busy, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(preferredHTTP)))
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if h, g, err := choosePorts(s, w); err != nil || h != ownHTTP || g != ownGevent {
		t.Fatalf("workspace ports not used when the preferred one is busy: %d %d %v", h, g, err)
	}
	ownBusy, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ownHTTP)))
	if err != nil {
		t.Fatal(err)
	}
	defer ownBusy.Close()
	h, g, err := choosePorts(s, w)
	if err != nil || h == preferredHTTP || h == ownHTTP || h == g || !available(h) || !available(g) {
		t.Fatalf("no free fallback: %d %d %v", h, g, err)
	}
}

func TestCommandLineQuoting(t *testing.T) {
	args := []string{"/env/bin/python", "--db-filter=^wm_x$", "it's"}
	if got := commandLine("/bin/bash", args); got != `/env/bin/python '--db-filter=^wm_x$' 'it'\''s'` {
		t.Fatal(got)
	}
	if got := commandLine("/usr/bin/fish", args); got != `/env/bin/python '--db-filter=^wm_x$' 'it\'s'` {
		t.Fatal(got)
	}
}

func TestDisposablePostgres(t *testing.T) {
	initdb := os.Getenv("OWM_TEST_INITDB")
	if initdb == "" {
		t.Skip("set OWM_TEST_INITDB to test against a temporary PostgreSQL cluster")
	}
	root := t.TempDir()
	pgctl := filepath.Join(filepath.Dir(initdb), "pg_ctl")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cluster := filepath.Join(root, "cluster")
	if out, err := exec.CommandContext(ctx, initdb, "-D", cluster, "--auth=trust", "--no-locale").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if out, err := exec.CommandContext(ctx, pgctl, "-D", cluster, "-l", filepath.Join(root, "postgres.log"), "-o", "-h '' -k "+root, "-w", "start").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	defer exec.Command(pgctl, "-D", cluster, "-m", "fast", "-w", "stop").Run()
	m, s, _ := fixture(t)
	s.DBHost = root
	s.DBPort = "5432"
	s.DBUser = ""
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a := createFixture(t, m, "pg-a")
	b := createFixture(t, m, "pg-b")
	a.DBMode = ""
	b.DBMode = ""
	if err := m.prepareDB(ctx, s, &a); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareDB(ctx, s, &b); err != nil {
		t.Fatal(err)
	}
	if _, err := pg(ctx, s, "psql", "--dbname="+a.Database, "-c", "CREATE TABLE workspace_a (id integer)"); err != nil {
		t.Fatal(err)
	}
	out, err := pg(ctx, s, "psql", "--dbname="+b.Database, "-Atc", "SELECT to_regclass('workspace_a') IS NULL")
	if err != nil || strings.TrimSpace(out) != "t" {
		t.Fatalf("database isolation: %s %v", out, err)
	}
	backup := filepath.Join(root, "backup")
	if _, err = m.Database(a.ID, "backup", backup, ""); err != nil {
		t.Fatal(err)
	}
	c := createFixture(t, m, "pg-restored")
	c.DBMode = "restore"
	c.DBSource = backup
	if err = m.prepareDB(ctx, s, &c); err != nil {
		t.Fatal(err)
	}
	out, err = pg(ctx, s, "psql", "--dbname="+c.Database, "-Atc", "SELECT to_regclass('workspace_a') IS NOT NULL")
	if err != nil || strings.TrimSpace(out) != "t" {
		t.Fatalf("database restoration: %s %v", out, err)
	}
	// Dropping needs no typed name and closes the sessions still connected (--force).
	if err = m.save("workspace", a.ID, a); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Terminal(a.ID, "postgres", "", ""); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out, _ := pg(ctx, s, "psql", "--dbname=postgres", "-Atc", "SELECT count(*) FROM pg_stat_activity WHERE datname = '"+a.Database+"'")
		if strings.TrimSpace(out) != "0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("psql did not connect")
		}
	}
	if _, err = m.Database(a.ID, "drop", "", ""); err != nil {
		t.Fatal(err)
	}
	out, err = pg(ctx, s, "psql", "--dbname=postgres", "-Atc", "SELECT count(*) FROM pg_database WHERE datname = '"+a.Database+"'")
	if err != nil || strings.TrimSpace(out) != "0" {
		t.Fatalf("database kept after the drop: %s %v", out, err)
	}
	if _, err = m.Database(b.ID, "info", "", ""); err != nil {
		t.Fatal(err)
	}
	// Removing a workspace drops the database it created, even with a session still connected.
	if err = m.save("workspace", b.ID, b); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Terminal(b.ID, "postgres", "", ""); err != nil {
		t.Fatal(err)
	}
	if err = m.Delete(b.ID, false); err != nil {
		t.Fatal(err)
	}
	out, err = pg(ctx, s, "psql", "--dbname=postgres", "-Atc", "SELECT count(*) FROM pg_database WHERE datname = '"+b.Database+"'")
	if err != nil || strings.TrimSpace(out) != "0" {
		t.Fatalf("database kept after removal: %s %v", out, err)
	}
}

func TestPTYLifecycle(t *testing.T) {
	m, s, _ := fixture(t)
	s.Shell = "/bin/bash"
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	events := make(chan TerminalEvent, 64)
	m.emit = func(name string, data any) {
		if name == "terminal" {
			events <- data.(TerminalEvent)
		}
	}
	a := createFixture(t, m, "terminal-a")
	b := createFixture(t, m, "terminal-b")
	first, err := m.Terminal(a.ID, "community", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Terminal(b.ID, "community", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.TerminalResize(second.Key, 40, 120); err != nil {
		t.Fatal(err)
	}
	m.TerminalClose(first.Key)
	if err = m.TerminalInput(second.Key, "printf 'PTY_%s\\n' SURVIVED\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(4 * time.Second)
	var output string
	for {
		select {
		case event := <-events:
			if event.Key == second.Key {
				output += string(event.Data)
			}
			if strings.Contains(output, "PTY_SURVIVED") {
				return
			}
		case <-deadline:
			t.Fatalf("interactive terminal did not respond: %q", output)
		}
	}
}

func withUpgrade(t *testing.T, m *Manager, s Settings, util bool) Settings {
	t.Helper()
	s.Upgrade = filepath.Join(t.TempDir(), "upgrade")
	seedRepo(t, s.Upgrade)
	// Like the real Upgrade repository: only master, which holds every version.
	runGit(t, s.Upgrade, "branch", "-m", "19.0", "master")
	runGit(t, s.Upgrade, "update-ref", "-d", "refs/remotes/odoo/19.0")
	runGit(t, s.Upgrade, "update-ref", "refs/remotes/odoo/master", "HEAD")
	s.UpgradeUtil = filepath.Join(t.TempDir(), "upgrade-util")
	if util {
		if err := os.MkdirAll(filepath.Join(s.UpgradeUtil, "src"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBranchCheckedOutInMainCloneAndChosenNewBranch(t *testing.T) {
	m, s, _ := fixture(t)
	s = withUpgrade(t, m, s, true)
	const branch = "master-pos-food-delivery-meji"
	runGit(t, s.Community, "switch", "-c", branch)
	runGit(t, s.Community, "commit", "--allow-empty", "-m", "task work")
	wantTask := runGit(t, s.Community, "rev-parse", "HEAD")
	wantBase := runGit(t, s.Enterprise, "rev-parse", "19.0")

	infos, err := m.Branches(branch)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]BranchInfo{}
	for _, info := range infos {
		byName[info.Name] = info
	}
	if !byName["community"].Exists || byName["community"].CheckedOut != s.Community || byName["enterprise"].Exists || byName["upgrade"].Exists {
		t.Fatalf("unexpected branch report %+v", infos)
	}

	w, err := m.Create(Workspace{Name: "Food delivery", Base: "19.0", Branch: branch, DBMode: "skip", Repos: []Repo{
		{Name: "community", Mode: "local"}, {Name: "enterprise", Mode: "detached"}, {Name: "upgrade", Mode: "new"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	community, _ := repoFor(w, "community")
	if got := runGit(t, community.Path, "branch", "--show-current"); got != branch {
		t.Fatalf("community checked out %q", got)
	}
	if got := runGit(t, community.Path, "rev-parse", "HEAD"); got != wantTask {
		t.Fatalf("community is not on the existing branch: %s", got)
	}
	if got := runGit(t, s.Community, "branch", "--show-current"); got != branch {
		t.Fatalf("the main clone was switched to %q", got)
	}
	enterprise, _ := repoFor(w, "enterprise")
	if got := runGit(t, enterprise.Path, "branch", "--show-current"); got != "" {
		t.Fatalf("enterprise should follow the base, got branch %q", got)
	}
	if got := runGit(t, enterprise.Path, "rev-parse", "HEAD"); got != wantBase {
		t.Fatalf("enterprise is not on the base: %s", got)
	}
	upgrade, _ := repoFor(w, "upgrade")
	if got := runGit(t, upgrade.Path, "branch", "--show-current"); got != branch {
		t.Fatalf("upgrade did not get the new branch: %q", got)
	}
	if upgrade.Base != "master" {
		t.Fatalf("upgrade based on %q, not master", upgrade.Base)
	}
	args, err := odooCommand(w, s, "server", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "--upgrade-path=" + filepath.Join(s.UpgradeUtil, "src") + ",../upgrade/migrations"
	if !slices.Contains(args, want) {
		t.Fatalf("missing %s in %v", want, args)
	}
}

func TestUpgradeFollowsMasterWhateverTheVersion(t *testing.T) {
	m, s, _ := fixture(t)
	s = withUpgrade(t, m, s, true)
	w, err := m.Create(Workspace{Name: "Upgrade on base", Base: "19.0", Branch: "19.0-task-meji", DBMode: "skip", Repos: []Repo{
		{Name: "community", Mode: "new"}, {Name: "upgrade", Mode: "base"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	upgrade, _ := repoFor(w, "upgrade")
	if upgrade.Base != "master" || upgrade.Branch != "master" {
		t.Fatalf("upgrade base %q, branch %q", upgrade.Base, upgrade.Branch)
	}
	if got := runGit(t, upgrade.Path, "branch", "--show-current"); got != "master" {
		t.Fatalf("upgrade checked out %q", got)
	}
	community, _ := repoFor(w, "community")
	if community.Base != "19.0" {
		t.Fatalf("community base %q", community.Base)
	}
}

func TestWithoutBranchCommunityAndEnterpriseFollowBase(t *testing.T) {
	m, s, _ := fixture(t)
	withUpgrade(t, m, s, true)
	// The fixtures have 19.0 checked out in the main clones, like master in a real setup.
	w, err := m.Create(Workspace{Name: "Quick look", Base: "19.0", DBMode: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Branch != "" || len(w.Repos) != 2 {
		t.Fatalf("branch %q, repositories %+v", w.Branch, w.Repos)
	}
	for _, r := range w.Repos {
		if r.Name == "upgrade" || runGit(t, r.Path, "branch", "--show-current") != "19.0" {
			t.Fatalf("%s is not on the base branch", r.Name)
		}
	}
	if !strings.HasPrefix(filepath.Base(w.Path), "19_0_quick_look-") {
		t.Fatalf("unexpected folder %s", w.Path)
	}
	if _, err = m.Create(Workspace{Name: "Bad", Base: "19.0", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "new"}}}); err == nil {
		t.Fatal("created a branch without a name")
	}
}

func TestBaseBranchIsCreatedFromTheRemoteWhenMissingLocally(t *testing.T) {
	m, s, _ := fixture(t)
	runGit(t, s.Community, "update-ref", "refs/remotes/odoo/saas-19.1", "HEAD")
	w, err := m.Create(Workspace{Name: "Saas", Base: "saas-19.1", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "base"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, w.Repos[0].Path, "branch", "--show-current"); got != "saas-19.1" {
		t.Fatalf("checked out %q", got)
	}
	if got := runGit(t, w.Repos[0].Path, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "odoo/saas-19.1" {
		t.Fatalf("upstream %q", got)
	}
}

func TestUpgradeRequiresUpgradeUtil(t *testing.T) {
	m, s, _ := fixture(t)
	withUpgrade(t, m, s, false)
	_, err := m.Create(Workspace{Name: "Upgrade", Base: "19.0", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "detached"}, {Name: "upgrade", Mode: "detached"}}})
	if err == nil || !strings.Contains(err.Error(), "upgrade-util") {
		t.Fatalf("expected an upgrade-util error, got %v", err)
	}
	if _, err = m.UpgradeUtil(); err == nil {
		t.Fatal("missing upgrade-util reported as present")
	}
}

func TestDiffStatsAddUpBranchAndUncommittedChanges(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "task/diff")
	community := w.Repos[0].Path
	// A clone does not inherit the main clone's local identity; CI has no global one.
	runGit(t, community, "config", "user.name", "Test")
	runGit(t, community, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(community, "feature.py"), []byte("a\nb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, community, "add", "feature.py")
	runGit(t, community, "commit", "-m", "feature")
	if err := os.WriteFile(filepath.Join(community, "tracked"), []byte("changed\nmore\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.Repos[1].Path, "notes.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := m.DiffStats(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Files != 2 || sum.Added != 4 || sum.Removed != 1 || sum.Commits != 1 || sum.Untracked != 1 {
		t.Fatalf("unexpected summary %+v", sum)
	}
}

// Git may print warnings on stderr, such as "unable to find all commit-graph files" in a shared clone
// whose source was repacked. They must not be read as part of a commit hash: the diff then went to 0.
func TestDiffStatsIgnoreGitWarnings(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "task/warnings")
	community := w.Repos[0].Path
	runGit(t, community, "config", "user.name", "Test")
	runGit(t, community, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(community, "feature.py"), []byte("a\nb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, community, "add", "feature.py")
	runGit(t, community, "commit", "-m", "feature")
	t.Setenv("GIT_TRACE", "1") // every git command now writes to stderr
	sum, err := m.DiffStats(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Added != 2 || sum.Commits != 1 || sum.Files != 1 {
		t.Fatalf("warnings read as output: %+v", sum)
	}
}

func TestWorkspaceFollowsTheBranchCheckedOutLater(t *testing.T) {
	m, _, _ := fixture(t)
	w, err := m.Create(Workspace{Name: "Quick look", Base: "19.0", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "base"}, {Name: "enterprise", Mode: "detached"}}})
	if err != nil {
		t.Fatal(err)
	}
	branch := func() (Workspace, bool) {
		t.Helper()
		sum, err := m.DiffStats(w.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.workspace(w.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got, sum.BranchChanged
	}
	// On the base branch and detached: no task branch, and nothing to save.
	if got, changed := branch(); changed || got.Branch != "" {
		t.Fatalf("branch %q, changed %v", got.Branch, changed)
	}
	runGit(t, w.Repos[1].Path, "switch", "-c", "19.0-task-meji")
	got, changed := branch()
	if !changed || got.Branch != "19.0-task-meji" || got.Repos[1].Branch != "19.0-task-meji" || got.Repos[0].Branch != "19.0" {
		t.Fatalf("branch not followed: changed %v, %+v", changed, got)
	}
	if _, changed = branch(); changed {
		t.Fatal("an unchanged branch was saved again")
	}
	runGit(t, w.Repos[1].Path, "switch", "--detach")
	if got, _ = branch(); got.Branch != "" || got.Repos[1].Branch != "" {
		t.Fatalf("detached HEAD still shows a branch: %+v", got)
	}
}

func TestFetchBaseUpdatesEveryRepositoryAndFastForwardsOnly(t *testing.T) {
	m, s, _ := fixture(t)
	w, err := m.Create(Workspace{Name: "Fetch", Base: "19.0", Branch: "task", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "base"}, {Name: "enterprise", Mode: "new"}}})
	if err != nil {
		t.Fatal(err)
	}
	community, enterprise := w.Repos[0].Path, w.Repos[1].Path
	old := runGit(t, enterprise, "rev-parse", "HEAD")
	runGit(t, enterprise, "branch", "-f", "19.0", old) // a local base branch, not checked out
	upstream := func(repo string) string {
		t.Helper()
		runGit(t, repo, "commit", "--allow-empty", "-m", "upstream")
		return runGit(t, repo, "rev-parse", "HEAD")
	}
	newCommunity, newEnterprise := upstream(s.Community), upstream(s.Enterprise)
	report, err := m.FetchBase(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	for repo, want := range map[string]map[string]string{
		community:  {"HEAD": newCommunity, "refs/remotes/odoo/19.0": newCommunity},
		enterprise: {"refs/heads/19.0": newEnterprise, "refs/remotes/odoo/19.0": newEnterprise, "HEAD": old},
	} {
		for ref, rev := range want {
			if got := runGit(t, repo, "rev-parse", ref); got != rev {
				t.Fatalf("%s %s is %s, want %s\n%s", filepath.Base(repo), ref, got, rev, report)
			}
		}
	}
	// A checked-out base branch with uncommitted changes is fetched but not moved.
	if err = os.WriteFile(filepath.Join(community, "tracked"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	newer := upstream(s.Community)
	if report, err = m.FetchBase(w.ID); err != nil || !strings.Contains(report, "uncommitted changes") {
		t.Fatalf("report %q, error %v", report, err)
	}
	if runGit(t, community, "rev-parse", "HEAD") != newCommunity || runGit(t, community, "rev-parse", "refs/remotes/odoo/19.0") != newer {
		t.Fatal("a dirty checked-out base branch was moved, or its remote branch not fetched")
	}
}

func TestRunbotBranchUsesTheBundleOfTheBranch(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "master-food-meji")
	head := runGit(t, w.Repos[0].Path, "rev-parse", "HEAD")
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/runbot/api/bundle/master-food-meji":
			if r.URL.Query().Get("project_id") != "1" {
				t.Errorf("missing project filter: %s", r.URL)
			}
			fmt.Fprint(rw, `[{"name":"master-food-meji","last_batch":{"id":77},"batches":[{"id":77},{"id":76}]}]`)
		case "/runbot/api/batch/77,76":
			if r.URL.Query().Get("logs") != "none" {
				t.Errorf("history should not load logs: %s", r.URL)
			}
			fmt.Fprint(rw, `[{"id":76,"state":"done"},{"id":77,"state":"done"}]`)
		case "/runbot/api/batch/77":
			fmt.Fprintf(rw, `[{"id":77,"state":"done","commits":[{"repo":"odoo","sha":%q},{"repo":"enterprise","sha":"0000"}]}]`, head)
		default:
			http.NotFound(rw, r)
		}
	}))
	defer server.Close()
	previous := runbotAPI
	runbotAPI = server.URL + "/runbot/api/"
	defer func() { runbotAPI = previous }()
	r, err := m.RunbotBranch(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "batch" || r.ID != "77" || r.CommitVerification != "Runbot tested other commits than your enterprise worktree" {
		t.Fatalf("unexpected report %+v", r)
	}
	batches, err := m.RunbotBatches(w.ID)
	if err != nil || len(batches) != 2 || batches[0]["id"] != float64(77) {
		t.Fatalf("history newest first: %v %v", batches, err)
	}
	runbotAPI = server.URL + "/missing/"
	if _, err = m.RunbotBranch(w.ID); err == nil {
		t.Fatal("missing bundle accepted")
	}
}

func TestDefaultModulesAreSavedCleanAndInstalledOnTheNewDatabase(t *testing.T) {
	m, s, _ := fixture(t)
	s.Modules = " point_of_sale , pos_restaurant,, "
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	saved, err := m.settings()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Modules != "point_of_sale,pos_restaurant" {
		t.Fatalf("modules saved as %q", saved.Modules)
	}
	s.Modules = "point_of_sale,--db-filter=x"
	if err = m.SaveSettings(s); err == nil {
		t.Fatal("an option was accepted as a module name")
	}
	w := Workspace{Path: "/work/x", Base: "19.0", Python: "/env/bin/python", Database: "wm_x", HTTP: 8069, Gevent: 8072, Modules: saved.Modules}
	args, err := odooCommandFor(w, Settings{}, "server", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), "-i point_of_sale,pos_restaurant") {
		t.Fatalf("modules not installed: %v", args)
	}
}

func TestEditorOpensTheWorktreeFolder(t *testing.T) {
	m, s, _ := fixture(t)
	w := createFixture(t, m, "open-editor")
	args := filepath.Join(t.TempDir(), "args")
	s.Editor = filepath.Join(t.TempDir(), "editor")
	if err := os.WriteFile(s.Editor, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+args+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := m.OpenResource(w.ID, "editor"); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for i := 0; i < 50 && len(got) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
		got, _ = os.ReadFile(args)
	}
	if strings.TrimSpace(string(got)) != w.Path {
		t.Fatalf("editor opened %q, want %q", got, w.Path)
	}
	if _, err := os.Stat(filepath.Join(w.Path, "config", "repositories.code-workspace")); !os.IsNotExist(err) {
		t.Fatalf("a workspace file was written: %v", err)
	}
}
