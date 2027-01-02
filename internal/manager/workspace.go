package manager

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dbPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
var unsafeName = regexp.MustCompile(`[^a-z0-9]+`)

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func slug(s string) string {
	return strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(s), "_"), "_")
}
func databaseName(name, id string) string {
	name = slug(name)
	if name == "" {
		name = "workspace"
	}
	if len(name) > 48 {
		name = name[:48]
	}
	return "wm_" + name + "_" + id[:8]
}
func command(ctx context.Context, dir, program string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, program, args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w\n%s", program, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// git runs git and returns what it printed on stdout, the value callers read. Warnings on stderr,
// such as "unable to find all commit-graph files" in a shared clone whose source was repacked, are
// left out, else they would be read as part of a commit hash or a status; they show only in errors.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir = dir
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git: %w\n%s", err, strings.TrimSpace(stderr.String()+"\n"+stdout.String()))
	}
	return stdout.String(), nil
}
func allocate(port, start int, used map[int]bool) (int, error) {
	if port != 0 {
		if port < 1024 || port > 65535 || used[port] || !available(port) {
			return 0, fmt.Errorf("port %d is unavailable", port)
		}
		used[port] = true
		return port, nil
	}
	if start < 1024 || start > 65535 {
		start = 8069
	}
	for i := start; i <= 65535; i++ {
		if !used[i] && available(i) {
			used[i] = true
			return i, nil
		}
	}
	return 0, errors.New("no available ports")
}
func available(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}
func remote(ctx context.Context, r Repo) (string, error) {
	out, err := git(ctx, r.Source, "remote")
	if err != nil {
		return "", err
	}
	names := strings.Fields(out)
	for _, n := range names {
		if n == r.Remote {
			return n, nil
		}
	}
	if r.Remote != "" {
		return "", fmt.Errorf("remote %q is missing in %s", r.Remote, r.Name)
	}
	for _, preferred := range []string{"odoo", "ent", "origin"} {
		for _, n := range names {
			if n == preferred {
				return n, nil
			}
		}
	}
	if len(names) == 1 {
		return names[0], nil
	}
	return "", nil
}
func revision(ctx context.Context, r Repo, base string) (string, error) {
	refs := []string{"refs/heads/" + base}
	if r.Remote != "" {
		refs = append([]string{"refs/remotes/" + r.Remote + "/" + base}, refs...)
	}
	if regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`).MatchString(base) {
		refs = append(refs, base)
	}
	for _, ref := range refs {
		if out, err := git(ctx, r.Source, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}"); err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", fmt.Errorf("revision %q is missing in %s. Fetch the repository and try again", base, r.Name)
}

// BranchInfo tells the new-workspace form whether a branch exists in a configured clone,
// and where it is already checked out.
type BranchInfo struct {
	Name, CheckedOut string
	Exists           bool
}

func localBranch(ctx context.Context, source, branch string) (bool, error) {
	_, err := git(ctx, source, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// checkedOutAt returns the worktree that has branch checked out, or "".
func checkedOutAt(ctx context.Context, source, branch string) (string, error) {
	out, err := git(ctx, source, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	path := ""
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		} else if line == "branch refs/heads/"+branch {
			return path, nil
		}
	}
	return "", nil
}

func (m *Manager) Branches(branch string) ([]BranchInfo, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" || strings.HasPrefix(branch, "-") {
		return nil, errors.New("invalid branch")
	}
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err = git(ctx, s.Community, "check-ref-format", "refs/heads/"+branch); err != nil {
		return nil, fmt.Errorf("invalid branch name %q", branch)
	}
	var result []BranchInfo
	for _, r := range []struct{ name, source string }{{"community", s.Community}, {"enterprise", s.Enterprise}, {"upgrade", s.Upgrade}} {
		if r.source == "" {
			continue
		}
		info := BranchInfo{Name: r.name}
		if info.Exists, err = localBranch(ctx, r.source, branch); err != nil {
			return nil, fmt.Errorf("%s: %w", r.name, err)
		}
		if info.Exists {
			if info.CheckedOut, err = checkedOutAt(ctx, r.source, branch); err != nil {
				return nil, fmt.Errorf("%s: %w", r.name, err)
			}
		}
		result = append(result, info)
	}
	return result, nil
}

// upgradeBase is the branch of the Upgrade repository, whatever the Odoo version of the workspace.
const upgradeBase = "master"

func upgradeUtil(s Settings) string {
	if s.UpgradeUtil != "" {
		return s.UpgradeUtil
	}
	if s.Upgrade == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.Upgrade), "upgrade-util")
}

// UpgradeUtil checks that the upgrade-util clone needed to run upgrade scripts exists.
func (m *Manager) UpgradeUtil() (string, error) {
	s, err := m.settings()
	if err != nil {
		return "", err
	}
	return checkUpgradeUtil(s)
}
func checkUpgradeUtil(s Settings) (string, error) {
	path := upgradeUtil(s)
	if path == "" {
		return "", errors.New("set the upgrade-util folder in Settings to use the Upgrade repository")
	}
	if info, err := os.Stat(filepath.Join(path, "src")); err != nil || !info.IsDir() {
		return "", fmt.Errorf("upgrade-util was not found at %s. Clone https://github.com/odoo/upgrade-util there or set its folder in Settings", path)
	}
	return path, nil
}

// automaticCheckout uses the branch when the clone already has it, and creates it from the base otherwise.
func automaticCheckout(ctx context.Context, r Repo) (Repo, error) {
	exists, err := localBranch(ctx, r.Source, r.Branch)
	if err != nil {
		return r, err
	}
	if exists {
		r.Mode = "local"
	} else {
		r.Mode = "new"
	}
	return r, nil
}

// ensureBase fetches the base branch when neither the remote nor a local branch has it yet.
func ensureBase(ctx context.Context, r Repo) error {
	if _, err := revision(ctx, r, r.Base); err == nil || r.Remote == "" {
		return nil
	}
	if _, err := git(ctx, r.Source, "check-ref-format", "refs/heads/"+r.Base); err != nil {
		return fmt.Errorf("invalid base branch %q: %w", r.Base, err)
	}
	ref := "refs/remotes/" + r.Remote + "/" + r.Base
	if _, err := git(ctx, r.Source, "fetch", "--", r.Remote, "refs/heads/"+r.Base+":"+ref); err != nil {
		return fmt.Errorf("fetch base branch %s: %w", r.Base, err)
	}
	return nil
}

func addRepo(ctx context.Context, r Repo, pr string) error {
	args := []string{"worktree", "add"}
	if r.Mode != "detached" {
		if strings.HasPrefix(r.Branch, "-") || r.Branch == "HEAD" {
			return errors.New("invalid branch")
		}
		if _, err := git(ctx, r.Source, "check-ref-format", "refs/heads/"+r.Branch); err != nil {
			return err
		}
	}
	if r.Clone {
		return cloneRepo(ctx, r, pr)
	}
	if r.Mode == "auto" {
		var err error
		r, err = automaticCheckout(ctx, r)
		if err != nil {
			return err
		}
	}
	switch r.Mode {
	case "local":
		if _, err := git(ctx, r.Source, "show-ref", "--verify", "refs/heads/"+r.Branch); err != nil {
			return err
		}
		elsewhere, err := checkedOutAt(ctx, r.Source, r.Branch)
		if err != nil {
			return err
		}
		if elsewhere != "" {
			// The same branch may already be checked out in the main clone: Git allows a second checkout only with --force.
			args = append(args, "--force")
		}
		args = append(args, r.Path, r.Branch)
	case "remote":
		if r.Remote == "" {
			return errors.New("a configured remote is required")
		}
		from := r.Base
		if from == "" {
			from = r.Branch
		}
		if _, err := git(ctx, r.Source, "check-ref-format", "refs/heads/"+from); err != nil {
			return err
		}
		ref := "refs/remotes/" + r.Remote + "/" + from
		if _, err := git(ctx, r.Source, "fetch", "--", r.Remote, "refs/heads/"+from+":"+ref); err != nil {
			return err
		}
		args = append(args, "-b", r.Branch, "--track", r.Path, ref)
	case "pr":
		repo, num, err := pullURL(pr)
		if err != nil {
			return err
		}
		expected := map[string]string{"community": "odoo", "enterprise": "enterprise", "upgrade": "upgrade"}
		if !strings.EqualFold(repo, "odoo/"+expected[r.Name]) {
			return fmt.Errorf("PR targets %s, expected odoo/%s", repo, expected[r.Name])
		}
		ref := "refs/workspace-manager/pulls/" + num
		if _, err = git(ctx, r.Source, "fetch", "--", githubGit+repo+".git", "+refs/pull/"+num+"/head:"+ref); err != nil {
			return err
		}
		args = append(args, "-b", r.Branch, r.Path, ref)
	case "base":
		// The base version as a branch (for example master), like a normal checkout, instead of a detached commit.
		if err := ensureBase(ctx, r); err != nil {
			return err
		}
		exists, err := localBranch(ctx, r.Source, r.Base)
		if err != nil {
			return err
		}
		remoteRef := "refs/remotes/" + r.Remote + "/" + r.Base
		_, remoteErr := git(ctx, r.Source, "rev-parse", "--verify", "--quiet", remoteRef)
		switch {
		case exists:
			elsewhere, err := checkedOutAt(ctx, r.Source, r.Base)
			if err != nil {
				return err
			}
			if elsewhere != "" {
				// The base branch is often checked out in the main clone or another workspace; share it.
				args = append(args, "--force")
			}
			args = append(args, r.Path, r.Base)
		case r.Remote != "" && remoteErr == nil:
			// No local branch yet: create it from the remote, tracking it.
			args = append(args, "--track", "-b", r.Base, r.Path, remoteRef)
		default:
			// A commit or tag rather than a branch: nothing to switch to.
			rev, err := revision(ctx, r, r.Base)
			if err != nil {
				return err
			}
			args = append(args, "--detach", r.Path, rev)
		}
	case "detached", "new", "":
		if err := ensureBase(ctx, r); err != nil {
			return err
		}
		rev, err := revision(ctx, r, r.Base)
		if err != nil {
			return err
		}
		if r.Mode == "detached" {
			args = append(args, "--detach", r.Path, rev)
		} else {
			args = append(args, "-b", r.Branch, r.Path, rev)
		}
	default:
		return errors.New("unknown repository checkout mode")
	}
	_, err := git(ctx, r.Source, args...)
	return err
}

func (m *Manager) Create(w Workspace) (Workspace, error) {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s, err := m.Snapshot()
	if err != nil {
		return w, err
	}
	w.Name = strings.TrimSpace(w.Name)
	w.Base = strings.TrimSpace(w.Base)
	w.Branch = strings.TrimSpace(w.Branch)
	if w.Name == "" || w.Base == "" {
		return w, errors.New("task name and base version are required")
	}
	if w.Modules, err = cleanModules(w.Modules); err != nil {
		return w, err
	}
	if w.PR = strings.TrimSpace(w.PR); w.PR != "" {
		if w.PR, err = cleanPullURL(w.PR); err != nil {
			return w, err
		}
		if w.Branch == "" && w.Path == "" {
			return w, errors.New("a pull request workspace needs the branch of the pull request: click Load PR")
		}
	}
	w.ID = newID()
	w.Open = true
	w.Archived = false
	w.Pinned = false
	w.Status = "creating"
	w.Conversations = nil
	w.DBManaged = false
	w.DatabaseProfile = &DatabaseProfile{Host: s.Settings.DBHost, Port: s.Settings.DBPort, User: s.Settings.DBUser}
	if w.Python == "" {
		w.Python = s.Settings.Python
	}
	if !filepath.IsAbs(w.Python) {
		return w, errors.New("Python must be an absolute executable path")
	}
	if _, err = os.Stat(w.Python); err != nil {
		return w, err
	}
	if err = validateExtra(w.Args); err != nil {
		return w, err
	}
	used := map[int]bool{}
	for _, old := range s.Workspaces {
		used[old.HTTP] = true
		used[old.Gevent] = true
		if old.Database == w.Database && w.Database != "" {
			return w, errors.New("database is already assigned to another workspace")
		}
	}
	if w.HTTP, err = allocate(w.HTTP, s.Settings.HTTPStart, used); err != nil {
		return w, err
	}
	if w.Gevent, err = allocate(w.Gevent, s.Settings.GeventStart, used); err != nil {
		return w, err
	}
	if w.Database == "" {
		w.Database = databaseName(w.Name+"_"+w.Task, w.ID)
	}
	if !dbPattern.MatchString(w.Database) {
		return w, errors.New("database must start with a lowercase letter and contain only lowercase ASCII letters, digits or underscores (63 maximum)")
	}
	switch w.DBMode {
	case "", "skip", "existing", "template", "restore":
	default:
		return w, errors.New("unknown database creation mode")
	}
	importing := w.Path != ""
	if importing {
		if !filepath.IsAbs(w.Path) {
			return w, errors.New("import path must be absolute")
		}
		w.Path, err = filepath.EvalSymlinks(filepath.Clean(w.Path))
		if err != nil {
			return w, err
		}
		for _, old := range s.Workspaces {
			if old.Path == w.Path {
				return w, errors.New("workspace directory already registered")
			}
		}
	} else {
		name := slug(w.Branch)
		if name == "" {
			name = slug(w.Base + "_" + w.Name)
		}
		if len(name) > 80 {
			name = name[:80]
		}
		w.Path = filepath.Join(s.Settings.Root, name+"-"+w.ID[:8])
	}
	sources := map[string]string{"community": s.Settings.Community, "enterprise": s.Settings.Enterprise, "upgrade": s.Settings.Upgrade}
	if len(w.Repos) == 0 {
		var target string
		if w.PR != "" && !importing {
			repository, _, err := pullURL(w.PR)
			if err != nil {
				return w, err
			}
			switch strings.ToLower(repository) {
			case "odoo/odoo":
				target = "community"
			case "odoo/enterprise":
				target = "enterprise"
			case "odoo/upgrade":
				target = "upgrade"
			default:
				return w, fmt.Errorf("unsupported Odoo pull request repository %s", repository)
			}
		}
		for _, name := range []string{"community", "enterprise", "upgrade"} {
			if sources[name] == "" {
				continue
			}
			if importing && name != "community" {
				if _, err := os.Lstat(filepath.Join(w.Path, name)); errors.Is(err, os.ErrNotExist) {
					continue
				} else if err != nil {
					return w, err
				}
			}
			mode := "auto"
			if w.Branch == "" {
				// Without a branch, Community and Enterprise are on the base branch; Upgrade is opt-in.
				if name == "upgrade" {
					continue
				}
				mode = "base"
			}
			if name == target {
				mode = "pr"
				target = ""
			}
			w.Repos = append(w.Repos, Repo{Name: name, Mode: mode})
		}
		if target != "" {
			return w, fmt.Errorf("configure the %s repository before checking out its pull request", target)
		}
	}
	seen := map[string]bool{}
	for i, r := range w.Repos {
		if sources[r.Name] == "" || seen[r.Name] {
			return w, fmt.Errorf("missing or duplicate source for %q", r.Name)
		}
		seen[r.Name] = true
		r.Source = sources[r.Name]
		r.Path = filepath.Join(w.Path, r.Name)
		if r.Branch == "" {
			r.Branch = w.Branch
		}
		if r.Base == "" && r.Mode != "remote" {
			r.Base = w.Base
			// Upgrade keeps the scripts of every version on master: it has no 19.0 or 20.0 branch.
			if r.Name == "upgrade" {
				r.Base = upgradeBase
			}
		}
		if r.Mode == "base" {
			r.Branch = r.Base
		}
		if r.Remote == "" {
			r.Remote = s.Settings.Remote
		}
		if importing {
			r.Branch, err = linkedBranch(ctx, r)
			r.Mode = "local"
			if r.Branch == "" {
				r.Mode = "detached"
			}
		} else {
			r.Remote, err = remote(ctx, r)
			r.Clone = true
		}
		if err != nil {
			return w, err
		}
		w.Repos[i] = r
	}
	if !seen["community"] {
		return w, errors.New("Community is required")
	}
	for _, r := range w.Repos {
		if w.Branch == "" && !importing && (r.Mode == "local" || r.Mode == "new" || r.Mode == "auto") {
			return w, fmt.Errorf("%s needs a branch name to check out or create a branch", r.Name)
		}
		if r.Name == "upgrade" {
			if _, err = checkUpgradeUtil(s.Settings); err != nil {
				return w, err
			}
		}
	}
	if !importing {
		if err = os.MkdirAll(s.Settings.Root, 0700); err != nil {
			return w, err
		}
		if err = os.Mkdir(w.Path, 0700); err != nil {
			return w, err
		}
	}
	if err = m.save("workspace", w.ID, w); err != nil {
		return w, err
	}
	return m.provision(ctx, s.Settings, w, importing)
}

func linkedBranch(ctx context.Context, r Repo) (string, error) {
	info, err := os.Lstat(filepath.Join(r.Path, ".git"))
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a linked worktree", r.Path)
	}
	common, err := git(ctx, r.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	source, err := git(ctx, r.Source, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(common) != strings.TrimSpace(source) {
		return "", fmt.Errorf("%s does not belong to the configured repository", r.Path)
	}
	branch, err := git(ctx, r.Path, "branch", "--show-current")
	return strings.TrimSpace(branch), err
}

func (m *Manager) Retry(id string) (Workspace, error) {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return w, err
	}
	if w.Status == "ready" {
		return w, errors.New("this workspace has already been provisioned")
	}
	if w.DBMode == "restore" && w.DBManaged {
		return w, errors.New("A partial database restore needs inspection. Restore into a new workspace and database, or drop the partial database before retrying.")
	}
	s, err := m.settings()
	if err != nil {
		return w, err
	}
	w.Status = "creating"
	if err = m.save("workspace", id, w); err != nil {
		return w, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return m.provision(ctx, s, w, true)
}

func (m *Manager) provision(ctx context.Context, s Settings, w Workspace, allowExisting bool) (Workspace, error) {
	fail := func(err error) (Workspace, error) {
		w.Status = err.Error()
		return w, errors.Join(err, m.save("workspace", w.ID, w))
	}
	for _, r := range w.Repos {
		if allowExisting {
			if _, err := os.Lstat(r.Path); err == nil && (r.Clone || isClone(r.Path)) {
				if !isClone(r.Path) {
					return fail(fmt.Errorf("%s exists but is not a workspace clone", r.Path))
				}
				continue
			} else if err == nil {
				branch, err := linkedBranch(ctx, r)
				if err != nil {
					return fail(err)
				}
				switch {
				case r.Mode == "base":
					if branch != r.Base && branch != "" {
						return fail(fmt.Errorf("%s branch changed during provisioning", r.Name))
					}
				case r.Mode == "detached" && branch != "" || r.Mode != "detached" && r.Branch != branch:
					return fail(fmt.Errorf("%s branch changed during provisioning", r.Name))
				}
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return fail(err)
			}
		}
		m.event("progress", "Creating "+r.Name+" worktree")
		if err := addRepo(ctx, r, w.PR); err != nil {
			return fail(fmt.Errorf("%s: %w", r.Name, err))
		}
	}
	for _, name := range []string{"logs", "data", "config"} {
		path := filepath.Join(w.Path, name)
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return fail(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			return fail(err)
		}
		if !info.IsDir() {
			return fail(fmt.Errorf("%s is not a directory", path))
		}
	}
	if err := ensureConfig(w); err != nil {
		return fail(err)
	}
	if !w.DBManaged {
		m.event("progress", "Preparing PostgreSQL database")
		if err := m.prepareDB(ctx, s, &w); err != nil {
			return fail(err)
		}
	}
	w.Status = "ready"
	if err := m.writeMetadata(w); err != nil {
		return fail(err)
	}
	return w, m.save("workspace", w.ID, w)
}

func (m *Manager) writeMetadata(w Workspace) error {
	f, err := os.OpenFile(filepath.Join(w.Path, "config", "workspace.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(w)
}

// Delete removes a workspace: it stops its server, jobs and terminals, drops the database it created,
// removes its linked worktrees and deletes its folder. Branches are kept. Uncommitted changes, or commits on a
// detached HEAD that no branch holds, stop the removal unless force is set.
func (m *Manager) Delete(id string, force bool) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	s, err := m.settings()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var present []Repo
	var unsaved []string
	for _, r := range w.Repos {
		if _, err := os.Lstat(r.Path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		present = append(present, r)
		dirty, err := git(ctx, r.Path, "status", "--porcelain", "--untracked-files=normal")
		if err != nil {
			return err
		}
		if strings.TrimSpace(dirty) != "" {
			unsaved = append(unsaved, r.Name+" has uncommitted changes")
			continue
		}
		if r.Clone || isClone(r.Path) {
			lost, err := unpushedWork(ctx, r)
			if err != nil {
				return err
			}
			if lost != "" {
				unsaved = append(unsaved, lost)
			}
		}
		if branch, _ := git(ctx, r.Path, "branch", "--show-current"); strings.TrimSpace(branch) == "" {
			lost, err := git(ctx, r.Path, "log", "-1", "--format=%H", "HEAD", "--not", "--branches", "--remotes")
			if err != nil {
				return err
			}
			if strings.TrimSpace(lost) != "" {
				unsaved = append(unsaved, r.Name+" has commits on a detached HEAD that no branch holds")
			}
		}
	}
	if len(unsaved) > 0 && !force {
		return fmt.Errorf("unsaved work: %s", strings.Join(unsaved, "; "))
	}
	if err = m.stopAll(id); err != nil {
		return err
	}
	// Only a database the manager created goes with the workspace; one attached with "Use existing" stays.
	// It is dropped before any file is deleted, so a failure leaves the workspace intact.
	if w.DBManaged && dbPattern.MatchString(w.Database) {
		if _, err = pg(ctx, withDB(s, w), "dropdb", "--if-exists", "--force", "--", w.Database); err != nil {
			return fmt.Errorf("drop database %s: %w", w.Database, err)
		}
	}
	for _, r := range present {
		if r.Clone || isClone(r.Path) {
			continue // deleted with the folder (a converted worktree is recognised by its .git folder)
		}
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		}
		if _, err := git(ctx, r.Source, append(args, "--", r.Path)...); err != nil {
			return err
		}
	}
	if err = removeFolder(s, w); err != nil {
		return err
	}
	for _, r := range w.Repos {
		_, _ = git(ctx, r.Source, "worktree", "prune")
	}
	return m.remove("workspace", id)
}

// removeFolder deletes the workspace folder, only when it is one the manager made or imported:
// inside the workspaces folder, or holding the manager's metadata file.
func removeFolder(s Settings, w Workspace) error {
	path := filepath.Clean(w.Path)
	if !filepath.IsAbs(path) || path == "/" {
		return fmt.Errorf("refusing to delete %q", w.Path)
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	root := filepath.Clean(s.Root)
	inside := root != "/" && strings.HasPrefix(path, root+string(filepath.Separator))
	if _, err := os.Stat(filepath.Join(path, "config", "workspace.json")); !inside && err != nil {
		return fmt.Errorf("%s is not a workspace folder; its worktrees were removed but the folder was kept", path)
	}
	return os.RemoveAll(path)
}

// stopAll stops the server, the running job and every terminal of a workspace.
func (m *Manager) stopAll(id string) error {
	_ = m.stopServer(id)
	m.mu.Lock()
	var done []chan struct{}
	for key, p := range m.processes {
		if strings.HasPrefix(key, id+":") {
			p.stop()
			done = append(done, p.done)
		}
	}
	for key, t := range m.terminals {
		if strings.HasPrefix(key, id+":") {
			t.stop()
			done = append(done, t.done)
		}
	}
	m.mu.Unlock()
	deadline := time.After(6 * time.Second)
	for _, c := range done {
		select {
		case <-c:
		case <-deadline:
			return errors.New("the workspace processes did not stop")
		}
	}
	return nil
}
