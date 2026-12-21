package manager

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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
	if err := m.Delete(a.ID, true); err == nil {
		t.Fatal("dirty worktree removal succeeded")
	}
	if got := runGit(t, s.Community, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	if err := m.Delete(b.ID, true); err != nil {
		t.Fatal(err)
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
	if err = reopened.Delete(w.ID, true); err != nil {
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
	w := Workspace{Path: "/work/x", Base: "15.0", Python: "/env/bin/python", Database: "wm_x", HTTP: 8069, Gevent: 8072, Args: []string{"--dev=all"}}
	args, err := odooCommand(w, Settings{}, "test", "/point_of_sale:TestPOS")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"--longpolling-port=8072", "--stop-after-init", "--test-tags=/point_of_sale:TestPOS", "--without-demo=all"} {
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
		if err := os.WriteFile(filepath.Join(w.Path, "community", "odoo-bin"), []byte("while true; do sleep 1; done\n"), 0600); err != nil {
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
	if _, err = m.Database(a.ID, "drop", "", a.Database); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Database(b.ID, "info", "", ""); err != nil {
		t.Fatal(err)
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

func TestAutomaticCheckoutAcrossRepositories(t *testing.T) {
	m, s, _ := fixture(t)
	s.Upgrade = filepath.Join(t.TempDir(), "upgrade")
	seedRepo(t, s.Upgrade)
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	const branch = "19.0-food-delivery-6122997-meji"
	runGit(t, s.Community, "branch", branch)
	development := filepath.Join(t.TempDir(), "enterprise-dev")
	seedRepo(t, development)
	runGit(t, development, "switch", "-c", branch)
	runGit(t, development, "commit", "--allow-empty", "-m", "development work")
	wantRemoteCommit := runGit(t, development, "rev-parse", "HEAD")
	runGit(t, s.Enterprise, "remote", "add", "ent-dev", development)
	wantBaseCommit := runGit(t, s.Upgrade, "rev-parse", "19.0")

	w, err := m.Create(Workspace{Name: "Food delivery", Task: "6122997", Base: "19.0", DBMode: "skip"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Branch != branch || len(w.Repos) != 3 {
		t.Fatalf("branch %q, repositories %+v", w.Branch, w.Repos)
	}
	for _, repo := range w.Repos {
		if got := runGit(t, repo.Path, "branch", "--show-current"); got != branch {
			t.Fatalf("%s checked out %q", repo.Name, got)
		}
	}
	enterprise, _ := repoFor(w, "enterprise")
	if got := runGit(t, enterprise.Path, "rev-parse", "HEAD"); got != wantRemoteCommit {
		t.Fatalf("Enterprise did not use the remote task branch: %s", got)
	}
	if got := runGit(t, enterprise.Path, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "ent-dev/"+branch {
		t.Fatalf("unexpected upstream %q", got)
	}
	upgrade, _ := repoFor(w, "upgrade")
	if got := runGit(t, upgrade.Path, "rev-parse", "HEAD"); got != wantBaseCommit {
		t.Fatalf("Upgrade did not branch from the selected base: %s", got)
	}
}

func TestAutomaticCheckoutDoesNotCreateBranchWhenRemoteIsUnavailable(t *testing.T) {
	_, s, _ := fixture(t)
	runGit(t, s.Community, "remote", "add", "odoo-dev", filepath.Join(t.TempDir(), "offline"))
	r := Repo{Name: "community", Source: s.Community, Path: filepath.Join(t.TempDir(), "workspace"), Branch: "requested-task", Base: "19.0", Remote: "odoo", Mode: "auto"}
	if err := addRepo(context.Background(), r, ""); err == nil || !strings.Contains(err.Error(), "odoo-dev") {
		t.Fatalf("expected remote lookup error, got %v", err)
	}
	if got := runGit(t, s.Community, "branch", "--list", r.Branch); got != "" {
		t.Fatalf("created a branch despite an inconclusive remote lookup: %s", got)
	}
}
