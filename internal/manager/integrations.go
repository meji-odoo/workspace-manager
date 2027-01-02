package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// prPath also takes the pages of a pull request (…/pull/123/files, /commits, /checks), as copied from the browser.
var prPath = regexp.MustCompile(`^/([a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+)/pull/([1-9][0-9]*)(?:/(?:files|commits|checks)(?:/[0-9a-fA-F]*)?)?/?$`)

// taskID is an odoo.com project task id, as typed in the Task ID field.
var taskID = regexp.MustCompile(`^[1-9][0-9]*$`)

func pullURL(raw string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err == nil && u.Scheme == "https" && u.Host == "github.com" && u.User == nil {
		if match := prPath.FindStringSubmatch(u.Path); match != nil {
			return match[1], match[2], nil
		}
	}
	return "", "", errors.New("provide a GitHub pull request URL, such as https://github.com/odoo/odoo/pull/123")
}

// cleanPullURL is the pull request's own address, without the page (files, commits) or anchor it was copied from.
func cleanPullURL(raw string) (string, error) {
	repo, num, err := pullURL(raw)
	if err != nil {
		return "", err
	}
	return "https://github.com/" + repo + "/pull/" + num, nil
}

var fields = "title,body,url,headRefName,headRefOid,baseRefName,headRepositoryOwner,state,reviewDecision,statusCheckRollup,comments,reviews"

func (m *Manager) PullRequest(raw string) (map[string]any, error) {
	repo, num, err := pullURL(raw)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, err := command(ctx, "", "gh", "pr", "view", num, "--repo", repo, "--json", fields)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	err = json.Unmarshal([]byte(out), &data)
	return data, err
}
func (m *Manager) Link(id, pr, runbot, tags string) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	if pr != "" {
		if pr, err = cleanPullURL(pr); err != nil {
			return err
		}
	}
	if runbot != "" {
		if _, _, err = runbotTarget(runbot); err != nil {
			return err
		}
	}
	w.PR = pr
	w.RunbotURL = runbot
	w.TestTags = tags
	return m.save("workspace", id, w)
}
func repoFor(w Workspace, name string) (Repo, error) {
	for _, r := range w.Repos {
		if r.Name == name {
			return r, nil
		}
	}
	return Repo{}, errors.New("repository is not in this workspace")
}
func (m *Manager) Git(id, name, action, value string) (string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	s, err := m.settings()
	if err != nil {
		return "", err
	}
	r, err := repoFor(w, name)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var args []string
	switch action {
	case "status":
		args = []string{"status", "--short", "--branch"}
	case "diff":
		args = []string{"diff", "--no-ext-diff", "--no-color", "--"}
	case "staged":
		args = []string{"diff", "--cached", "--no-ext-diff", "--no-color", "--"}
	case "branches":
		args = []string{"branch", "--all", "--no-color"}
	case "fetch":
		args = []string{"fetch", "--all"}
	case "pull":
		args = []string{"-c", "rebase.autoStash=false", "pull", "--rebase", "--no-autostash"}
	case "stage", "unstage":
		if value == "" || filepath.IsAbs(value) || value == ".." || strings.HasPrefix(filepath.Clean(value), "../") {
			return "", errors.New("provide a repository-relative file path")
		}
		if action == "stage" {
			args = []string{"--literal-pathspecs", "add", "--", value}
		} else {
			args = []string{"--literal-pathspecs", "restore", "--staged", "--", value}
		}
	case "commit":
		if strings.TrimSpace(value) == "" {
			return "", errors.New("commit message is required")
		}
		args = []string{"commit", "-m", value}
	case "push":
		dest := s.PushRemote
		if dest == "" {
			dest = r.Remote
		}
		if dest == "" {
			return "", errors.New("configure a development remote")
		}
		args = []string{"push", "--set-upstream", "--", dest, "HEAD"}
	case "open", "pr-create":
		if action == "open" {
			return command(ctx, r.Path, "gh", "repo", "view", "--web")
		}
		return command(ctx, r.Path, "gh", "pr", "create", "--fill", "--base", r.Base)
	default:
		return "", errors.New("unknown Git operation")
	}
	if action != "status" && action != "diff" && action != "staged" && action != "branches" {
		m.mutation.Lock()
		defer m.mutation.Unlock()
	}
	// Shown in the Git section: git's messages on stderr (push and fetch progress) are part of it.
	return command(ctx, r.Path, "git", args...)
}
func (m *Manager) OpenResource(id, kind string) error {
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	s, err := m.settings()
	if err != nil {
		return err
	}
	op := s.Browser
	if op == "" {
		op = "xdg-open"
	}
	var path string
	switch kind {
	case "odoo":
		path = odooURL(m.odooPort(w), "")
	case "pr":
		if _, _, err = pullURL(w.PR); err != nil {
			return err
		}
		path = w.PR
	case "task":
		task := strings.TrimPrefix(strings.TrimSpace(w.Task), "#")
		if !taskID.MatchString(task) {
			return fmt.Errorf("the task ID %q is not a number", w.Task)
		}
		path = "https://www.odoo.com/mail/view?model=project.task&res_id=" + task
	case "folder":
		op = "xdg-open"
		path = w.Path
	case "editor":
		if s.Editor == "" {
			return errors.New("configure an editor")
		}
		// The worktree folder itself: the editor shows every repository and reads the .vscode settings there.
		op = s.Editor
		path = w.Path
	default:
		return errors.New("unknown resource")
	}
	c := exec.Command(op, path)
	if err = c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

var runbotID = regexp.MustCompile(`^[1-9][0-9]*$`)

// runbotAPI is a variable so tests can point it at a local server.
var runbotAPI = "https://runbot.odoo.com/runbot/api/"

func runbotTarget(raw string) (string, string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "runbot.odoo.com" || u.User != nil {
		return "", "", errors.New("provide a public HTTPS Runbot URL")
	}
	var kind, id string
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if !runbotID.MatchString(parts[i+1]) {
			continue
		}
		if parts[i] == "build" && parts[0] == "runbot" {
			return "build", parts[i+1], nil
		}
		if parts[i] == "error" || (parts[i] == "batch" && parts[0] == "runbot") {
			kind, id = parts[i], parts[i+1]
		}
	}
	if id == "" {
		return "", "", errors.New("no Runbot build, batch or error ID in URL")
	}
	return kind, id, nil
}

type RunbotReport struct {
	URL, Kind, ID, CommitVerification string
	Refreshed                         time.Time
	Record, Parent, RelatedBuild      map[string]any
}

func runbotFetch(ctx context.Context, client *http.Client, kind, id string) (map[string]any, error) {
	endpoint := runbotAPI + kind + "/" + id + "?depth=3&logs=errors"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Runbot returned %s", res.Status)
	}
	var records []map[string]any
	if err = json.NewDecoder(io.LimitReader(res.Body, 12<<20)).Decode(&records); err != nil {
		return nil, err
	}
	if len(records) != 1 {
		return nil, errors.New("Runbot record unavailable")
	}
	return records[0], nil
}
func buildRef(record map[string]any, keys ...string) string {
	for _, key := range keys {
		if id, ok := record[key].(float64); ok && id > 0 {
			return fmt.Sprintf("%.0f", id)
		}
	}
	return ""
}
func report(ctx context.Context, client *http.Client, raw, head string) (RunbotReport, error) {
	kind, id, err := runbotTarget(raw)
	if err != nil {
		return RunbotReport{}, err
	}
	r := RunbotReport{URL: raw, Kind: kind, ID: id, Refreshed: time.Now(), CommitVerification: "Unverified commit"}
	r.Record, err = runbotFetch(ctx, client, kind, id)
	if err != nil {
		return r, err
	}
	if kind == "build" {
		if parent := buildRef(r.Record, "parent_id"); parent != "" {
			r.Parent, err = runbotFetch(ctx, client, "build", parent)
			if err != nil {
				return r, err
			}
		}
	}
	if kind == "error" {
		if related := buildRef(r.Record, "last_seen_build_id", "first_seen_build_id"); related != "" {
			r.RelatedBuild, err = runbotFetch(ctx, client, "build", related)
			if err != nil {
				return r, err
			}
		}
	}
	if head != "" {
		for _, obj := range []map[string]any{r.Record, r.Parent, r.RelatedBuild} {
			if commits, ok := obj["commits"].([]any); ok && len(commits) > 0 {
				r.CommitVerification = "Current PR head not present"
				for _, c := range commits {
					if commit, ok := c.(map[string]any); ok && commit["sha"] == head {
						r.CommitVerification = "Matches current PR head"
						return r, nil
					}
				}
				break
			}
		}
	}
	return r, nil
}
func (m *Manager) Runbot(raw, head string) (RunbotReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return report(ctx, client, raw, head)
}
func (m *Manager) Ports(id string, httpPort, gevent int) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	if m.active(id) {
		return errors.New("close workspace processes before reassigning ports")
	}
	state, err := m.Snapshot()
	if err != nil {
		return err
	}
	used := map[int]bool{}
	for _, other := range state.Workspaces {
		if other.ID != id {
			used[other.HTTP] = true
			used[other.Gevent] = true
		}
	}
	w.HTTP, err = allocate(httpPort, state.Settings.HTTPStart, used)
	if err != nil {
		return err
	}
	w.Gevent, err = allocate(gevent, state.Settings.GeventStart, used)
	if err != nil {
		return err
	}
	return m.save("workspace", id, w)
}
func (m *Manager) reorderImpl(ids []string) error {
	sorted := append([]string{}, ids...)
	sort.Strings(sorted)
	for i := 1; i < len(sorted); i++ {
		if sorted[i] == sorted[i-1] {
			return errors.New("duplicate workspace")
		}
	}
	for i, id := range ids {
		w, err := m.workspace(id)
		if err != nil {
			return err
		}
		w.Position = i
		if err = m.save("workspace", id, w); err != nil {
			return err
		}
	}
	return nil
}
func (m *Manager) Reorder(ids []string) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	return m.reorderImpl(ids)
}

// Notify shows a desktop notification with notify-send (package libnotify-bin). Without it, nothing is shown.
func (m *Manager) Notify(title, body string) error {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := command(ctx, "", "notify-send", "--app-name=Odoo Workspace Manager", "--icon=odoo-workspace-manager", "--", title, body)
	return err
}
