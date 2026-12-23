package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// runbotRepo maps a workspace repository to its name on Runbot.
var runbotRepo = map[string]string{"community": "odoo", "enterprise": "enterprise", "upgrade": "upgrade"}

// RunbotBranch finds the Runbot bundle named like the workspace branch (R&D project) and reports its
// last batch, checking that Runbot tested the commits the worktrees are on.
func (m *Manager) RunbotBranch(id string) (RunbotReport, error) {
	return m.RunbotBatch(id, "")
}

// RunbotBatch reports one batch of the branch bundle in full (builds, children and error logs),
// or its last batch when batch is empty.
func (m *Manager) RunbotBatch(id, batch string) (RunbotReport, error) {
	w, err := m.workspace(id)
	if err != nil {
		return RunbotReport{}, err
	}
	if w.Branch == "" {
		return RunbotReport{}, errors.New("this workspace follows the base version: Runbot results exist only for a task branch")
	}
	if batch != "" && !runbotID.MatchString(batch) {
		return RunbotReport{}, errors.New("invalid batch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	if batch == "" {
		if batch, err = lastBatch(ctx, client, w.Branch); err != nil {
			return RunbotReport{}, err
		}
	}
	r, err := report(ctx, client, "https://runbot.odoo.com/runbot/batch/"+batch, "")
	if err != nil {
		return r, err
	}
	r.CommitVerification = verifyCommits(ctx, w, r.Record)
	return r, nil
}

// RunbotBatches lists the last batches of the branch bundle, newest first, each with its builds
// (one per trigger) but without logs, like the bundle page of Runbot.
func (m *Manager) RunbotBatches(id string) ([]map[string]any, error) {
	w, err := m.workspace(id)
	if err != nil {
		return nil, err
	}
	if w.Branch == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	var bundles []struct {
		Name    string
		Batches []struct{ ID int }
	}
	if err = runbotGet(ctx, client, runbotAPI+"bundle/"+url.PathEscape(w.Branch)+"?project_id=1&batch_history=10", &bundles); err != nil {
		return nil, err
	}
	var ids []string
	for _, b := range bundles {
		if b.Name == w.Branch {
			for _, batch := range b.Batches {
				ids = append(ids, strconv.Itoa(batch.ID))
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var batches []map[string]any
	if err = runbotGet(ctx, client, runbotAPI+"batch/"+strings.Join(ids, ",")+"?depth=0&logs=none", &batches); err != nil {
		return nil, err
	}
	sort.SliceStable(batches, func(i, j int) bool {
		a, _ := batches[i]["id"].(float64)
		b, _ := batches[j]["id"].(float64)
		return a > b
	})
	return batches, nil
}

func runbotGet(ctx context.Context, client *http.Client, endpoint string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Runbot returned %s", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 12<<20)).Decode(into)
}

func lastBatch(ctx context.Context, client *http.Client, branch string) (string, error) {
	var bundles []struct {
		Name      string
		LastBatch json.RawMessage `json:"last_batch"`
	}
	if err := runbotGet(ctx, client, runbotAPI+"bundle/"+url.PathEscape(branch)+"?project_id=1", &bundles); err != nil {
		return "", err
	}
	for _, b := range bundles {
		if b.Name != branch {
			continue
		}
		var batch struct{ ID int }
		if json.Unmarshal(b.LastBatch, &batch) != nil || batch.ID == 0 {
			return "", fmt.Errorf("Runbot has no batch for %s yet", branch)
		}
		return strconv.Itoa(batch.ID), nil
	}
	return "", fmt.Errorf("Runbot has no bundle named %s. Push the branch to your development remote first", branch)
}

// verifyCommits compares the commits of a Runbot batch with the HEAD of each worktree.
func verifyCommits(ctx context.Context, w Workspace, batch map[string]any) string {
	tested := map[string]string{}
	if commits, ok := batch["commits"].([]any); ok {
		for _, c := range commits {
			if commit, ok := c.(map[string]any); ok {
				repo, _ := commit["repo"].(string)
				sha, _ := commit["sha"].(string)
				tested[repo] = sha
			}
		}
	}
	var stale []string
	for _, r := range w.Repos {
		head, err := git(ctx, r.Path, "rev-parse", "HEAD")
		if err != nil {
			continue
		}
		if sha, ok := tested[runbotRepo[r.Name]]; ok && sha != strings.TrimSpace(head) {
			stale = append(stale, r.Name)
		}
	}
	if len(stale) == 0 {
		return "Matches your workspace commits"
	}
	return "Runbot tested other commits than your " + strings.Join(stale, ", ") + " worktree"
}

type RepoDiff struct {
	Name                             string
	Files, Added, Removed, Untracked int
	Commits                          int
}
type DiffSummary struct {
	Files, Added, Removed, Untracked, Commits int
	Repos                                     []RepoDiff
	// BranchChanged is true when the saved branches were updated to the checked-out ones.
	BranchChanged bool
}

// DiffStats adds up, for every repository, the changes of the branch since the base version
// (commits and uncommitted edits of tracked files) and counts untracked files.
func (m *Manager) DiffStats(id string) (DiffSummary, error) {
	w, err := m.workspace(id)
	if err != nil {
		return DiffSummary{}, err
	}
	if w.Status != "ready" {
		return DiffSummary{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var sum DiffSummary
	for _, r := range w.Repos {
		d, err := repoDiff(ctx, w, r)
		if err != nil {
			return sum, fmt.Errorf("%s: %w", r.Name, err)
		}
		sum.Files += d.Files
		sum.Added += d.Added
		sum.Removed += d.Removed
		sum.Untracked += d.Untracked
		sum.Commits += d.Commits
		sum.Repos = append(sum.Repos, d)
	}
	sort.SliceStable(sum.Repos, func(i, j int) bool {
		return sum.Repos[i].Added+sum.Repos[i].Removed > sum.Repos[j].Added+sum.Repos[j].Removed
	})
	sum.BranchChanged, err = m.followBranches(ctx, w)
	return sum, err
}

// followBranches saves the branch checked out in each repository, so a branch created or switched to
// in a terminal shows in the header, the search and Runbot. The workspace branch is the first one that is
// not the repository's base (a repository left on its base branch is not the task's branch), or none.
func (m *Manager) followBranches(ctx context.Context, w Workspace) (bool, error) {
	current := map[string]string{}
	for _, r := range w.Repos {
		out, err := git(ctx, r.Path, "branch", "--show-current")
		if err != nil {
			return false, nil // a repository being rewritten is read again at the next refresh
		}
		current[r.Name] = strings.TrimSpace(out)
	}
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(w.ID) // saved again, as other changes may have happened meanwhile
	if err != nil || w.Status != "ready" {
		return false, err
	}
	branch, changed := "", false
	for i, r := range w.Repos {
		b, ok := current[r.Name]
		if !ok {
			continue
		}
		if r.Branch != b {
			w.Repos[i].Branch, changed = b, true
		}
		base := r.Base
		if base == "" {
			base = w.Base
		}
		if branch == "" && b != base {
			branch = b
		}
	}
	if w.Branch != branch {
		w.Branch, changed = branch, true
	}
	if !changed {
		return false, nil
	}
	return true, m.save("workspace", w.ID, w)
}

func repoDiff(ctx context.Context, w Workspace, r Repo) (RepoDiff, error) {
	d := RepoDiff{Name: r.Name}
	base := r.Base
	if base == "" {
		base = w.Base
	}
	from := "HEAD"
	if rev, err := revision(ctx, Repo{Name: r.Name, Source: r.Path, Remote: r.Remote}, base); err == nil {
		if mb, err := git(ctx, r.Path, "merge-base", "HEAD", rev); err == nil {
			from = strings.TrimSpace(mb)
		}
	}
	if from != "HEAD" {
		count, err := git(ctx, r.Path, "rev-list", "--count", from+"..HEAD")
		if err != nil {
			return d, err
		}
		d.Commits, _ = strconv.Atoi(strings.TrimSpace(count))
	}
	out, err := git(ctx, r.Path, "diff", "--numstat", "--end-of-options", from)
	if err != nil {
		return d, err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		d.Files++
		added, _ := strconv.Atoi(fields[0])
		removed, _ := strconv.Atoi(fields[1])
		d.Added += added
		d.Removed += removed
	}
	untracked, err := git(ctx, r.Path, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return d, err
	}
	if s := strings.TrimSpace(untracked); s != "" {
		d.Untracked = len(strings.Split(s, "\n"))
	}
	return d, nil
}

// FetchBase fetches the base branch of every repository of the workspace from its remote (odoo, ent, …),
// in parallel, and fast-forwards the local branch of that name when it can: checked out and clean, or not
// checked out and behind. It never merges, rebases or resets; what it skips is said in the report.
func (m *Manager) FetchBase(id string) (string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	if w.Status != "ready" {
		return "", errors.New("the workspace is not ready")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	reports := make([]string, len(w.Repos))
	failed := make([]bool, len(w.Repos))
	var wg sync.WaitGroup
	for i, r := range w.Repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			report, err := fetchBase(ctx, w, r)
			reports[i] = report
			if err != nil {
				failed[i] = true
				reports[i] = fmt.Sprintf("%s: %v", r.Name, err)
			}
		}()
	}
	wg.Wait()
	report := strings.Join(reports, "\n")
	if slices.Contains(failed, true) {
		return "", errors.New(report)
	}
	return report, nil
}

var commitID = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

func fetchBase(ctx context.Context, w Workspace, r Repo) (string, error) {
	base := r.Base
	if base == "" {
		base = w.Base
	}
	switch {
	case base == "" || commitID.MatchString(base):
		return r.Name + ": no base branch to fetch", nil
	case r.Remote == "":
		return "", errors.New("no remote to fetch " + base + " from (set one in Settings)")
	}
	tracking := "refs/remotes/" + r.Remote + "/" + base
	short := func(rev string) string { return rev[:min(len(rev), 10)] }
	before, _ := git(ctx, r.Path, "rev-parse", "--verify", "--quiet", tracking)
	if _, err := git(ctx, r.Path, "fetch", "--no-tags", "--end-of-options", r.Remote, "+refs/heads/"+base+":"+tracking); err != nil {
		return "", err
	}
	after, err := git(ctx, r.Path, "rev-parse", "--verify", tracking)
	if err != nil {
		return "", err
	}
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	line := fmt.Sprintf("%s: %s/%s is up to date (%s)", r.Name, r.Remote, base, short(after))
	if before != after {
		line = fmt.Sprintf("%s: %s/%s updated %s → %s", r.Name, r.Remote, base, short(before), short(after))
		if before == "" {
			line = fmt.Sprintf("%s: %s/%s fetched (%s)", r.Name, r.Remote, base, short(after))
		}
	}
	local, err := git(ctx, r.Path, "rev-parse", "--verify", "--quiet", "refs/heads/"+base)
	if err != nil {
		return line, nil // no local branch of that name to update
	}
	local = strings.TrimSpace(local)
	switch {
	case local == after:
		return line, nil
	case !isAncestor(ctx, r.Path, local, after):
		return line + "; local " + base + " has its own commits, left as is", nil
	}
	current, _ := git(ctx, r.Path, "branch", "--show-current")
	if strings.TrimSpace(current) != base {
		if _, err = git(ctx, r.Path, "update-ref", "refs/heads/"+base, after, local); err != nil {
			return "", err
		}
		return line + "; local " + base + " fast-forwarded", nil
	}
	if dirty, err := git(ctx, r.Path, "status", "--porcelain", "--untracked-files=no"); err != nil || strings.TrimSpace(dirty) != "" {
		return line + "; " + base + " is checked out with uncommitted changes, left as is", nil
	}
	if _, err = git(ctx, r.Path, "merge", "--ff-only", "--quiet", after); err != nil {
		return "", err
	}
	return line + "; checked-out " + base + " fast-forwarded", nil
}

func isAncestor(ctx context.Context, dir, ancestor, rev string) bool {
	_, err := git(ctx, dir, "merge-base", "--is-ancestor", ancestor, rev)
	return err == nil
}
