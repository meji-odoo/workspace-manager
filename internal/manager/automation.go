package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// baseOf is the base branch of a repository of the workspace (Upgrade has its own, master).
func baseOf(w Workspace, r Repo) string {
	if r.Base != "" {
		return r.Base
	}
	return w.Base
}

// moduleOf is the Odoo module a changed file belongs to, or "": enterprise/<module>/…,
// community addons/<module>/… and odoo/addons/<module>/…, when the module has its manifest.
func moduleOf(root, path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	var dir []string
	switch {
	case len(parts) > 2 && parts[0] == "addons":
		dir = parts[:2]
	case len(parts) > 3 && parts[0] == "odoo" && parts[1] == "addons":
		dir = parts[:3]
	case len(parts) > 1:
		dir = parts[:1]
	default:
		return ""
	}
	name := dir[len(dir)-1]
	if !moduleName.MatchString(name) {
		return ""
	}
	if info, err := os.Stat(filepath.Join(append([]string{root}, append(dir, "__manifest__.py")...)...)); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return name
}

// modulesOf adds the modules of the listed files (one per line) to found.
func modulesOf(root, files string, found map[string]bool) {
	for _, path := range strings.Split(files, "\n") {
		if path = strings.TrimSpace(path); path != "" {
			if name := moduleOf(root, path); name != "" {
				found[name] = true
			}
		}
	}
}

func sortedKeys(set map[string]bool) []string {
	list := make([]string, 0, len(set))
	for key := range set {
		list = append(list, key)
	}
	sort.Strings(list)
	return list
}

// ChangedModules lists the Odoo modules the workspace changes: its branch's commits since the base, its
// uncommitted changes and its new files, in Community and Enterprise. Upgrade scripts are not modules.
func (m *Manager) ChangedModules(id string) ([]string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return nil, err
	}
	if w.Status != "ready" {
		return nil, errors.New("the workspace is not ready")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	found := map[string]bool{}
	for _, r := range w.Repos {
		if r.Name == "upgrade" {
			continue
		}
		from := "HEAD"
		if rev, err := revision(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote}, baseOf(w, r)); err == nil {
			if mb, err := git(ctx, r.Path, "merge-base", "HEAD", rev); err == nil {
				from = strings.TrimSpace(mb)
			}
		}
		// --no-renames: a file moved from one module to another changes both.
		files, err := git(ctx, r.Path, "diff", "--name-only", "--no-renames", "--end-of-options", from)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Name, err)
		}
		modulesOf(r.Path, files, found)
		untracked, err := git(ctx, r.Path, "ls-files", "--others", "--exclude-standard")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Name, err)
		}
		modulesOf(r.Path, untracked, found)
	}
	return sortedKeys(found), nil
}

// BaseUpdate is what UpdateFromBase did.
type BaseUpdate struct {
	Report string
	// Modules changed by the update, to update in the database.
	Modules []string
	// Conflict is the repository left in a rebase with conflicts, and Files its conflicting files.
	Conflict string
	Files    []string
}

func rebasing(ctx context.Context, dir string) bool {
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		path, err := git(ctx, dir, "rev-parse", "--git-path", name)
		if err != nil {
			continue
		}
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		if _, err = os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func conflicts(ctx context.Context, dir string) []string {
	out, _ := git(ctx, dir, "diff", "--name-only", "--diff-filter=U")
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

// UpdateFromBase fetches the base branch of each repository and puts the workspace on top of it: a task
// branch is rebased, a base branch or a detached base commit moves forward. It stops at the first
// conflict and leaves that rebase in progress, to be resolved or aborted. It lists the modules the update
// changed, so the database can be updated.
func (m *Manager) UpdateFromBase(id string) (result BaseUpdate, err error) {
	w, err := m.workspace(id)
	if err != nil {
		return result, err
	}
	if w.Status != "ready" {
		return result, errors.New("the workspace is not ready")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var lines []string
	modules := map[string]bool{}
	defer func() {
		result.Report = strings.Join(lines, "\n")
		result.Modules = sortedKeys(modules)
	}()
	for _, r := range w.Repos {
		base := baseOf(w, r)
		if rebasing(ctx, r.Path) {
			result.Conflict, result.Files = r.Name, conflicts(ctx, r.Path)
			lines = append(lines, r.Name+": a rebase is already in progress. Resolve it or abort it first.")
			return result, nil
		}
		before, err := git(ctx, r.Path, "rev-parse", "HEAD")
		if err != nil {
			return result, fmt.Errorf("%s: %w", r.Name, err)
		}
		before = strings.TrimSpace(before)
		line, err := fetchBase(ctx, w, r)
		if err != nil {
			return result, fmt.Errorf("%s: %w", r.Name, err)
		}
		lines = append(lines, line)
		if base == "" || commitID.MatchString(base) || r.Remote == "" {
			continue
		}
		tracking := "refs/remotes/" + r.Remote + "/" + base
		current, _ := git(ctx, r.Path, "branch", "--show-current")
		current = strings.TrimSpace(current)
		dirty, err := git(ctx, r.Path, "status", "--porcelain", "--untracked-files=no")
		if err != nil {
			return result, fmt.Errorf("%s: %w", r.Name, err)
		}
		switch {
		case current == base:
			// fetchBase fast-forwarded it when it could.
		case isAncestor(ctx, r.Path, tracking, "HEAD"):
			lines = append(lines, r.Name+": already on top of "+r.Remote+"/"+base)
		case strings.TrimSpace(dirty) != "":
			lines = append(lines, r.Name+": has uncommitted changes, not updated. Commit or stash them, then update again.")
		case current == "":
			if !isAncestor(ctx, r.Path, "HEAD", tracking) {
				lines = append(lines, r.Name+": detached on a commit that is not in "+base+", left as is")
				break
			}
			if _, err = git(ctx, r.Path, "checkout", "--quiet", "--detach", tracking); err != nil {
				return result, fmt.Errorf("%s: %w", r.Name, err)
			}
			lines = append(lines, r.Name+": moved to the new "+base)
		default:
			_, err = git(ctx, r.Path, "-c", "core.editor=true", "-c", "rebase.autoStash=false", "rebase", "--quiet", tracking)
			if files := conflicts(ctx, r.Path); len(files) > 0 {
				result.Conflict, result.Files = r.Name, files
				lines = append(lines, fmt.Sprintf("%s: conflict while rebasing %s on %s/%s, in %s. The rebase is left in progress: resolve it, or abort it.", r.Name, current, r.Remote, base, strings.Join(files, ", ")))
				modulesOf(r.Path, strings.Join(files, "\n"), modules)
				return result, nil
			}
			if err != nil {
				return result, fmt.Errorf("%s: %w", r.Name, err)
			}
			lines = append(lines, r.Name+": "+current+" rebased on "+r.Remote+"/"+base)
		}
		after, err := git(ctx, r.Path, "rev-parse", "HEAD")
		if err != nil {
			return result, fmt.Errorf("%s: %w", r.Name, err)
		}
		if after = strings.TrimSpace(after); after != before && r.Name != "upgrade" {
			files, err := git(ctx, r.Path, "diff", "--name-only", "--no-renames", before, after)
			if err != nil {
				return result, fmt.Errorf("%s: %w", r.Name, err)
			}
			modulesOf(r.Path, files, modules)
		}
	}
	return result, nil
}

// AbortRebase stops the rebase UpdateFromBase left in progress in a repository of the workspace.
func (m *Manager) AbortRebase(id, name string) error {
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	r, err := repoFor(w, name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if !rebasing(ctx, r.Path) {
		return errors.New("no rebase is in progress in " + name)
	}
	_, err = git(ctx, r.Path, "rebase", "--abort")
	return err
}

// FetchStatus is the last background fetch of the base branches.
type FetchStatus struct {
	Last, Report, Error string
	Running             bool
}

// fetchInterval reads the BackgroundFetch setting: empty for every 30 minutes, "off", or minutes.
func fetchInterval(s Settings) time.Duration {
	switch value := strings.TrimSpace(s.BackgroundFetch); value {
	case "":
		return 30 * time.Minute
	case "off":
		return 0
	default:
		minutes, err := strconv.Atoi(value)
		if err != nil || minutes <= 0 {
			return 0
		}
		return time.Duration(max(minutes, 5)) * time.Minute
	}
}

// RunBackgroundFetch fetches the base branches at the interval of Settings until ctx ends, a minute
// after the app starts and then at each interval.
func (m *Manager) RunBackgroundFetch(ctx context.Context) {
	started := time.Now()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s, err := m.settings()
		if err != nil {
			continue
		}
		every := fetchInterval(s)
		m.fetch.Lock()
		last := m.fetch.last
		m.fetch.Unlock()
		if every == 0 || (last.IsZero() && time.Since(started) < time.Minute) || (!last.IsZero() && time.Since(last) < every) {
			continue
		}
		_, _ = m.FetchAllBases()
	}
}

// BackgroundFetchStatus is the state of the background fetch, for Settings.
func (m *Manager) BackgroundFetchStatus() FetchStatus {
	m.fetch.Lock()
	defer m.fetch.Unlock()
	status := FetchStatus{Report: m.fetch.report, Error: m.fetch.err, Running: m.fetch.running}
	if !m.fetch.last.IsZero() {
		status.Last = m.fetch.last.Format(time.RFC3339)
	}
	return status
}

// quietGit runs git without ever asking for a password: in the background nobody can answer.
func quietGit(ctx context.Context, dir string, args ...string) error {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "SSH_ASKPASS=true")
	var output bytes.Buffer
	c.Stdout, c.Stderr = &output, &output
	if err := c.Run(); err != nil {
		return fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(output.String()))
	}
	return nil
}

// FetchAllBases fetches, in each main clone, the base branches its workspaces follow and the default
// version of Settings, into the remote-tracking branches only (odoo/master, say): no local branch and
// no checkout changes. Each workspace then gets the new remote-tracking branch of its base from its main
// clone, without the network, so "behind base" counts and new workspaces are up to date.
func (m *Manager) FetchAllBases() (string, error) {
	m.fetch.Lock()
	if m.fetch.running {
		m.fetch.Unlock()
		return "", errors.New("a fetch is already running")
	}
	m.fetch.running = true
	m.fetch.Unlock()
	report, err := m.fetchAllBases()
	m.fetch.Lock()
	m.fetch.running, m.fetch.last, m.fetch.report, m.fetch.err = false, time.Now(), report, ""
	if err != nil {
		m.fetch.err = err.Error()
	}
	m.fetch.Unlock()
	m.event("fetched", m.BackgroundFetchStatus())
	return report, err
}

func (m *Manager) fetchAllBases() (string, error) {
	s, err := m.Snapshot()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	sources := map[string]string{"community": s.Settings.Community, "enterprise": s.Settings.Enterprise, "upgrade": s.Settings.Upgrade}
	bases := map[string]map[string]bool{}
	add := func(name, base string) {
		if sources[name] == "" || base == "" || commitID.MatchString(base) {
			return
		}
		if bases[name] == nil {
			bases[name] = map[string]bool{}
		}
		bases[name][base] = true
	}
	for name := range sources {
		if name == "upgrade" {
			add(name, upgradeBase)
		} else {
			add(name, s.Settings.Base)
		}
	}
	var workspaces []Workspace
	for _, w := range s.Workspaces {
		if w.Status != "ready" || w.Archived {
			continue
		}
		workspaces = append(workspaces, w)
		for _, r := range w.Repos {
			add(r.Name, baseOf(w, r))
		}
	}
	names := make([]string, 0, len(bases))
	for name := range bases {
		names = append(names, name)
	}
	sort.Strings(names)
	reports := make([]string, len(names))
	failures := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reports[i], failures[i] = fetchSource(ctx, name, sources[name], s.Settings.Remote, sortedKeys(bases[name]))
		}()
	}
	wg.Wait()
	var lines []string
	for _, report := range reports {
		if report != "" {
			lines = append(lines, report)
		}
	}
	// The workspaces get the remote-tracking branches of their main clone. A workspace being worked on
	// only sees its odoo/<base> move: its branches and files are never touched.
	updated := 0
	for _, w := range workspaces {
		for _, r := range w.Repos {
			base := baseOf(w, r)
			if !r.Clone || r.Remote == "" || base == "" || commitID.MatchString(base) || sources[r.Name] == "" {
				continue
			}
			ref := "refs/remotes/" + r.Remote + "/" + base
			before, _ := git(ctx, r.Path, "rev-parse", "--verify", "--quiet", ref)
			copyRef(ctx, Repo{Source: sources[r.Name], Path: r.Path}, ref)
			if after, _ := git(ctx, r.Path, "rev-parse", "--verify", "--quiet", ref); after != before {
				updated++
			}
		}
	}
	if updated > 0 {
		lines = append(lines, fmt.Sprintf("%d workspace repositories see the new base", updated))
	}
	return strings.Join(lines, "\n"), errors.Join(failures...)
}

func fetchSource(ctx context.Context, name, source, configured string, bases []string) (string, error) {
	remoteName, err := remote(ctx, Repo{Name: name, Source: source, Remote: configured})
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if remoteName == "" {
		return name + ": no remote to fetch from", nil
	}
	var fetched []string
	var failures []error
	for _, base := range bases {
		if _, err := git(ctx, source, "check-ref-format", "refs/heads/"+base); err != nil {
			continue
		}
		// One base at a time: a base missing on the remote (a local-only branch) does not stop the others.
		if err := quietGit(ctx, source, "fetch", "--quiet", "--no-tags", "--end-of-options", remoteName, "+refs/heads/"+base+":refs/remotes/"+remoteName+"/"+base); err != nil {
			failures = append(failures, fmt.Errorf("%s %s: %w", name, base, err))
			continue
		}
		fetched = append(fetched, remoteName+"/"+base)
	}
	report := ""
	if len(fetched) > 0 {
		report = name + ": fetched " + strings.Join(fetched, ", ")
	}
	return report, errors.Join(failures...)
}

// ForwardPort is an open forward-port pull request of the forward-port bot that stopped on a conflict,
// in a pull request of yours.
type ForwardPort struct {
	Repo, URL, Title, Branch, Base string
	Number                         int
	// Files are the conflicting files the bot reported.
	Files []string
}

// conflictLine is a conflict git reported: "CONFLICT (content): Merge conflict in <file>", or another kind
// that starts with the file ("CONFLICT (modify/delete): <file> deleted in …").
var conflictLine = regexp.MustCompile(`(?m)^CONFLICT \([^)]*\): (?:Merge conflict in )?(\S+)`)

// ForwardPorts lists the open forward-ports of your pull requests that have a conflict to resolve: the
// bot labels them "conflict" and mentions you in its comment.
func (m *Manager) ForwardPorts() ([]ForwardPort, error) {
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	if s.GitHubToken == "" {
		return nil, errors.New("add a GitHub token in Settings › GitHub to find your forward-ports")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var user struct{ Login string }
	if err = github(ctx, s.GitHubToken, http.MethodGet, "/user", nil, &user); err != nil {
		return nil, err
	}
	if user.Login == "" {
		return nil, errors.New("GitHub did not say whose token this is")
	}
	var found struct {
		Items []struct {
			Number        int
			Title         string
			HTMLURL       string `json:"html_url"`
			RepositoryURL string `json:"repository_url"`
		}
	}
	q := url.Values{"q": {"is:pr is:open label:forwardport label:conflict mentions:" + user.Login}, "sort": {"updated"}, "per_page": {"30"}}
	if err = github(ctx, s.GitHubToken, http.MethodGet, "/search/issues?"+q.Encode(), nil, &found); err != nil {
		return nil, err
	}
	result := []ForwardPort{}
	for _, item := range found.Items {
		repo := strings.TrimPrefix(item.RepositoryURL, githubAPI+"/repos/")
		if !slices.Contains([]string{"odoo/odoo", "odoo/enterprise"}, strings.ToLower(repo)) {
			continue
		}
		path := "/repos/" + repo + "/pulls/" + strconv.Itoa(item.Number)
		var pull struct {
			Head, Base struct{ Ref string }
		}
		if err = github(ctx, s.GitHubToken, http.MethodGet, path, nil, &pull); err != nil {
			return nil, err
		}
		var comments []struct{ Body string }
		if err = github(ctx, s.GitHubToken, http.MethodGet, "/repos/"+repo+"/issues/"+strconv.Itoa(item.Number)+"/comments?per_page=100", nil, &comments); err != nil {
			return nil, err
		}
		files := map[string]bool{}
		for _, c := range comments {
			for _, match := range conflictLine.FindAllStringSubmatch(c.Body, -1) {
				files[match[1]] = true
			}
		}
		result = append(result, ForwardPort{Repo: repo, URL: "https://github.com/" + repo + "/pull/" + strconv.Itoa(item.Number), Title: item.Title,
			Branch: pull.Head.Ref, Base: pull.Base.Ref, Number: item.Number, Files: sortedKeys(files)})
	}
	return result, nil
}
