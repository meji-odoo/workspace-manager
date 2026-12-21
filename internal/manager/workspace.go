package manager

import (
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
	"slices"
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
func taskBranch(base, name, task string) string {
	topic := strings.ReplaceAll(slug(name), "_", "-")
	if topic == "" {
		topic = "task"
	}
	if len(topic) > 80 {
		topic = strings.TrimRight(topic[:80], "-")
	}
	if id := strings.ReplaceAll(slug(task), "_", "-"); id != "" {
		topic += "-" + id
	}
	return base + "-" + topic + "-meji"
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
func git(ctx context.Context, dir string, args ...string) (string, error) {
	return command(ctx, dir, "git", args...)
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
func branchExists(ctx context.Context, source, remoteName, branch string) (bool, error) {
	_, err := git(ctx, source, "ls-remote", "--exit-code", "--heads", "--", remoteName, "refs/heads/"+branch)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return false, nil
	}
	return err == nil, err
}

func automaticCheckout(ctx context.Context, r Repo) (Repo, error) {
	if _, err := git(ctx, r.Source, "show-ref", "--verify", "--quiet", "refs/heads/"+r.Branch); err == nil {
		r.Mode = "local"
		return r, nil
	} else {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return r, err
		}
	}
	out, err := git(ctx, r.Source, "remote")
	if err != nil {
		return r, err
	}
	names := strings.Fields(out)
	priority := []string{"odoo-dev", "ent-dev", r.Remote}
	for _, name := range names {
		if !slices.Contains(priority, name) {
			priority = append(priority, name)
		}
	}
	var lookupErr error
	for _, name := range priority {
		if name == "" || !slices.Contains(names, name) {
			continue
		}
		found, err := branchExists(ctx, r.Source, name, r.Branch)
		if err != nil {
			lookupErr = errors.Join(lookupErr, fmt.Errorf("check %s: %w", name, err))
			continue
		}
		if found {
			r.Mode, r.Remote, r.Base = "remote", name, r.Branch
			return r, nil
		}
	}
	if lookupErr != nil {
		return r, lookupErr
	}
	r.Mode = "new"
	if _, err := revision(ctx, r, r.Base); err != nil && r.Remote != "" {
		if _, err := git(ctx, r.Source, "check-ref-format", "refs/heads/"+r.Base); err != nil {
			return r, fmt.Errorf("invalid base branch %q: %w", r.Base, err)
		}
		ref := "refs/remotes/" + r.Remote + "/" + r.Base
		if _, err := git(ctx, r.Source, "fetch", "--", r.Remote, "refs/heads/"+r.Base+":"+ref); err != nil {
			return r, fmt.Errorf("fetch base branch %s: %w", r.Base, err)
		}
	}
	return r, nil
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
		if _, err = git(ctx, r.Source, "fetch", "--", "https://github.com/"+repo+".git", "+refs/pull/"+num+"/head:"+ref); err != nil {
			return err
		}
		args = append(args, "-b", r.Branch, r.Path, ref)
	case "detached", "new", "":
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
	if w.Branch == "" {
		w.Branch = taskBranch(w.Base, w.Name, w.Task)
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
		}
		if err != nil {
			return w, err
		}
		w.Repos[i] = r
	}
	if !seen["community"] {
		return w, errors.New("Community is required")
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
			if _, err := os.Lstat(r.Path); err == nil {
				branch, err := linkedBranch(ctx, r)
				if err != nil {
					return fail(err)
				}
				if r.Mode == "detached" && branch != "" || r.Mode != "detached" && r.Branch != branch {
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
func (m *Manager) Delete(id string, removeTrees bool) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	if m.active(id) {
		return errors.New("stop the server, test runner and terminals first")
	}
	if removeTrees {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, r := range w.Repos {
			if _, err := os.Lstat(r.Path); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			dirty, err := git(ctx, r.Path, "status", "--porcelain", "--untracked-files=all")
			if err != nil {
				return err
			}
			if dirty != "" {
				return fmt.Errorf("%s contains uncommitted changes", r.Name)
			}
			ahead, err := git(ctx, r.Path, "log", "-1", "--format=%H", "HEAD", "--not", "--remotes")
			if err != nil {
				return err
			}
			if strings.TrimSpace(ahead) != "" {
				return fmt.Errorf("%s has commits outside known remote tracking branches", r.Name)
			}
		}
		for _, r := range w.Repos {
			if _, err := os.Lstat(r.Path); errors.Is(err, os.ErrNotExist) {
				continue
			}
			if _, err := git(ctx, r.Source, "worktree", "remove", "--", r.Path); err != nil {
				return err
			}
		}
	}
	return m.remove("workspace", id)
}
