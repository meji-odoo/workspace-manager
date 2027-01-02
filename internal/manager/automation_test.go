package manager

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// commitIn commits files in a repository: path → content.
func commitIn(t *testing.T, repo, message string, files map[string]string) string {
	t.Helper()
	for path, text := range files {
		writeFile(t, filepath.Join(repo, path), text)
		runGit(t, repo, "add", "--", path)
	}
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", message)
	return runGit(t, repo, "rev-parse", "HEAD")
}

func TestPullRequestAddressesCopiedFromAnyPageAreAccepted(t *testing.T) {
	for _, raw := range []string{"https://github.com/odoo/odoo/pull/123", " https://github.com/odoo/odoo/pull/123/ ", "https://github.com/odoo/odoo/pull/123/files",
		"https://github.com/odoo/odoo/pull/123/commits/abc123", "https://github.com/odoo/odoo/pull/123#issuecomment-1", "https://github.com/odoo/odoo/pull/123/checks?x=1"} {
		if clean, err := cleanPullURL(raw); err != nil || clean != "https://github.com/odoo/odoo/pull/123" {
			t.Fatalf("%q: %q %v", raw, clean, err)
		}
	}
	for _, raw := range []string{"https://github.com/odoo/odoo/issues/123", "http://github.com/odoo/odoo/pull/123", "https://github.com/odoo/odoo/pull/123/other"} {
		if _, err := cleanPullURL(raw); err == nil {
			t.Fatalf("%q accepted", raw)
		}
	}
}

// The pull request of your own branch, checked out in your main clone: git clone copies that branch,
// which used to make the checkout fail with "a branch named … already exists".
func TestPullRequestOfTheBranchCheckedOutInTheMainClone(t *testing.T) {
	m, s, _ := fixture(t)
	s.Upgrade = "" // the default would be the real Upgrade clone of this computer
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	hub := t.TempDir()
	runGit(t, hub, "clone", "--quiet", "--bare", s.Community, filepath.Join(hub, "odoo", "odoo.git"))
	old := githubGit
	githubGit = hub + "/"
	defer func() { githubGit = old }()
	runGit(t, s.Community, "checkout", "--quiet", "-b", "master-fix-meji")
	local := commitIn(t, s.Community, "local work", map[string]string{"local": "x"})
	// The pull request has other commits than the local branch: they win in the workspace.
	bare := filepath.Join(hub, "odoo", "odoo.git")
	runGit(t, s.Community, "push", "--quiet", bare, "19.0:refs/pull/5/head")
	pr := runGit(t, bare, "rev-parse", "refs/pull/5/head")
	if _, err := m.Create(Workspace{Name: "Fix", Base: "19.0", DBMode: "skip", PR: "https://github.com/odoo/odoo/pull/5/files"}); err == nil || !strings.Contains(err.Error(), "Load PR") {
		t.Fatalf("without the branch: %v", err)
	}
	w, err := m.Create(Workspace{Name: "Fix", Base: "19.0", Branch: "master-fix-meji", DBMode: "skip", PR: "https://github.com/odoo/odoo/pull/5/files"})
	if err != nil {
		t.Fatal(err)
	}
	community := w.Repos[0].Path
	if w.PR != "https://github.com/odoo/odoo/pull/5" || runGit(t, community, "branch", "--show-current") != "master-fix-meji" || runGit(t, community, "rev-parse", "HEAD") != pr {
		t.Fatalf("PR %q, checkout %s at %s (local %s)", w.PR, runGit(t, community, "branch", "--show-current"), runGit(t, community, "rev-parse", "HEAD"), local)
	}
	if out, _ := git(context.Background(), community, "config", "branch.master-fix-meji.remote"); strings.TrimSpace(out) == localRemote {
		t.Fatal("the branch still tracks the main clone")
	}
	if runGit(t, s.Community, "rev-parse", "master-fix-meji") != local {
		t.Fatal("the main clone's branch was changed")
	}
}

func TestChangedModulesComeFromTheBranchAndTheUncommittedChanges(t *testing.T) {
	m, s, _ := fixture(t)
	commitIn(t, s.Community, "modules", map[string]string{
		"addons/point_of_sale/__manifest__.py": "{}", "addons/point_of_sale/models.py": "",
		"addons/pos_restaurant/__manifest__.py": "{}", "addons/stock/__manifest__.py": "{}",
		"odoo/addons/base/__manifest__.py": "{}", "odoo/addons/base/res.py": "",
	})
	commitIn(t, s.Enterprise, "modules", map[string]string{"pos_iot/__manifest__.py": "{}", "pos_iot/a.py": ""})
	runGit(t, s.Community, "update-ref", "refs/remotes/odoo/19.0", "HEAD")
	runGit(t, s.Enterprise, "update-ref", "refs/remotes/odoo/19.0", "HEAD")
	w, err := m.Create(Workspace{Name: "Mods", Base: "19.0", Branch: "task", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "new"}, {Name: "enterprise", Mode: "new"}}})
	if err != nil {
		t.Fatal(err)
	}
	community, enterprise := w.Repos[0].Path, w.Repos[1].Path
	if got, err := m.ChangedModules(w.ID); err != nil || len(got) != 0 {
		t.Fatalf("nothing changed yet: %v %v", got, err)
	}
	commitIn(t, community, "work", map[string]string{"addons/point_of_sale/models.py": "x", "odoo/models.py": "x"})
	writeFile(t, filepath.Join(community, "odoo/addons/base/res.py"), "uncommitted")
	writeFile(t, filepath.Join(enterprise, "pos_iot/new.py"), "untracked")
	writeFile(t, filepath.Join(community, "addons/pos_restaurant/new.py"), "untracked")
	got, err := m.ChangedModules(w.ID)
	if want := []string{"base", "point_of_sale", "pos_iot", "pos_restaurant"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v %v, want %v", got, err, want)
	}
}

func TestUpdateFromBaseRebasesAndStopsAtAConflict(t *testing.T) {
	m, s, _ := fixture(t)
	commitIn(t, s.Community, "modules", map[string]string{"addons/point_of_sale/__manifest__.py": "{}", "addons/stock/__manifest__.py": "{}", "addons/stock/a.py": "1"})
	runGit(t, s.Community, "update-ref", "refs/remotes/odoo/19.0", "HEAD")
	w, err := m.Create(Workspace{Name: "Update", Base: "19.0", Branch: "task", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "new"}, {Name: "enterprise", Mode: "base"}}})
	if err != nil {
		t.Fatal(err)
	}
	community, enterprise := w.Repos[0].Path, w.Repos[1].Path
	runGit(t, community, "config", "user.name", "Test") // the rebase commits
	runGit(t, community, "config", "user.email", "test@example.invalid")
	commitIn(t, community, "mine", map[string]string{"addons/point_of_sale/mine.py": "mine"})
	upstream := commitIn(t, s.Community, "upstream", map[string]string{"addons/stock/a.py": "2"})
	upstreamEnterprise := commitIn(t, s.Enterprise, "upstream", map[string]string{"tracked": "new"})
	update, err := m.UpdateFromBase(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if update.Conflict != "" || !slices.Equal(update.Modules, []string{"stock"}) || !strings.Contains(update.Report, "task rebased on odoo/19.0") {
		t.Fatalf("update %+v", update)
	}
	if runGit(t, community, "rev-parse", "HEAD~1") != upstream || runGit(t, community, "log", "-1", "--format=%s") != "mine" {
		t.Fatal("task was not rebased on the new base")
	}
	if runGit(t, enterprise, "rev-parse", "HEAD") != upstreamEnterprise {
		t.Fatal("the base branch was not fast-forwarded")
	}
	// Nothing new: nothing moves.
	if update, err = m.UpdateFromBase(w.ID); err != nil || len(update.Modules) != 0 || !strings.Contains(update.Report, "already on top") {
		t.Fatalf("second update %+v %v", update, err)
	}
	// Uncommitted changes: that repository is left alone.
	writeFile(t, filepath.Join(community, "addons/point_of_sale/mine.py"), "dirty")
	commitIn(t, s.Community, "upstream 2", map[string]string{"addons/stock/b.py": "2"})
	if update, err = m.UpdateFromBase(w.ID); err != nil || !strings.Contains(update.Report, "uncommitted changes") {
		t.Fatalf("dirty update %+v %v", update, err)
	}
	runGit(t, community, "checkout", "--", ".")
	// A conflict stops the update and leaves the rebase to resolve or abort.
	commitIn(t, community, "mine 2", map[string]string{"addons/stock/a.py": "mine"})
	commitIn(t, s.Community, "upstream 3", map[string]string{"addons/stock/a.py": "theirs"})
	head := runGit(t, community, "rev-parse", "HEAD")
	if update, err = m.UpdateFromBase(w.ID); err != nil || update.Conflict != "community" || !slices.Equal(update.Files, []string{"addons/stock/a.py"}) {
		t.Fatalf("conflict %+v %v", update, err)
	}
	if update, err = m.UpdateFromBase(w.ID); err != nil || update.Conflict != "community" || !strings.Contains(update.Report, "already in progress") {
		t.Fatalf("while rebasing %+v %v", update, err)
	}
	if err = m.AbortRebase(w.ID, "community"); err != nil {
		t.Fatal(err)
	}
	if runGit(t, community, "rev-parse", "HEAD") != head || m.AbortRebase(w.ID, "community") == nil {
		t.Fatal("abort did not restore the branch")
	}
}

func TestServerCanUpdateModulesAsItStarts(t *testing.T) {
	w := Workspace{Path: t.TempDir(), Base: "master", Python: "/env/bin/python", Database: "demo", Repos: []Repo{{Name: "community"}}}
	args, err := odooCommandFor(w, Settings{}, "server", "point_of_sale, stock", true)
	if err != nil || !slices.Equal(args[len(args)-2:], []string{"-u", "point_of_sale,stock"}) {
		t.Fatalf("got %v %v", args, err)
	}
	if _, err = odooCommandFor(w, Settings{}, "server", "bad name", true); err == nil {
		t.Fatal("invalid module accepted")
	}
	// A new database installs its modules instead.
	if args, _ = odooCommandFor(w, Settings{}, "server", "stock", false); slices.Contains(args, "-u") {
		t.Fatalf("first start: %v", args)
	}
}

func TestBackgroundFetchUpdatesTheMainClonesAndTheWorkspaces(t *testing.T) {
	m, s, _ := fixture(t)
	s.Upgrade = "" // the default would be the real Upgrade clone of this computer
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w, err := m.Create(Workspace{Name: "Bg", Base: "19.0", Branch: "task", DBMode: "skip", Repos: []Repo{{Name: "community", Mode: "new"}, {Name: "enterprise", Mode: "base"}}})
	if err != nil {
		t.Fatal(err)
	}
	// The remote moves on; the main clone does not know yet.
	upstream := t.TempDir()
	runGit(t, upstream, "clone", "--quiet", s.Community, "repo")
	moved := commitIn(t, filepath.Join(upstream, "repo"), "upstream", map[string]string{"new": "x"})
	runGit(t, s.Community, "remote", "set-url", "odoo", filepath.Join(upstream, "repo"))
	head := runGit(t, w.Repos[0].Path, "rev-parse", "HEAD")
	report, err := m.FetchAllBases()
	if err != nil {
		t.Fatal(err)
	}
	if runGit(t, s.Community, "rev-parse", "refs/remotes/odoo/19.0") != moved || runGit(t, w.Repos[0].Path, "rev-parse", "refs/remotes/odoo/19.0") != moved {
		t.Fatalf("not fetched: %s", report)
	}
	if runGit(t, w.Repos[0].Path, "rev-parse", "HEAD") != head || runGit(t, s.Community, "rev-parse", "refs/heads/19.0") == moved {
		t.Fatal("a branch was moved")
	}
	if status := m.BackgroundFetchStatus(); status.Last == "" || status.Error != "" || !strings.Contains(status.Report, "community: fetched odoo/19.0") {
		t.Fatalf("status %+v", status)
	}
	for value, want := range map[string]int{"": 30, "off": 0, "60": 60, "1": 5, "x": 0} {
		if got := fetchInterval(Settings{BackgroundFetch: value}); int(got.Minutes()) != want {
			t.Fatalf("%q: %v", value, got)
		}
	}
}

func TestForwardPortConflictsAreFoundOnGitHub(t *testing.T) {
	m, s, _ := fixture(t)
	if _, err := m.ForwardPorts(); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("without a token: %v", err)
	}
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = rw.Write([]byte(`{"login": "me"}`))
		case "/search/issues":
			query = r.URL.Query().Get("q")
			_, _ = rw.Write([]byte(`{"items": [
				{"number": 9, "title": "[FIX] pos: x", "html_url": "h", "repository_url": "` + githubAPI + `/repos/odoo/odoo"},
				{"number": 3, "title": "other", "repository_url": "` + githubAPI + `/repos/someone/else"}]}`))
		case "/repos/odoo/odoo/pulls/9":
			_, _ = rw.Write([]byte(`{"head": {"ref": "saas-19.1-x-fw"}, "base": {"ref": "saas-19.1"}}`))
		case "/repos/odoo/odoo/issues/9/comments":
			_, _ = rw.Write([]byte(`[{"body": "status"}, {"body": "@me cherrypicking of pull request odoo/odoo#1 failed.\n\nstdout:\n` + "```" + `\nAuto-merging a.py\nCONFLICT (content): Merge conflict in addons/point_of_sale/a.py\nCONFLICT (modify/delete): addons/pos/b.js deleted in HEAD and modified in 1a2b (x). Version 1a2b (x) of addons/pos/b.js left in tree.\n` + "```" + `"}]`))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer server.Close()
	old := githubAPI
	githubAPI = server.URL
	defer func() { githubAPI = old }()
	s.GitHubToken = "tok"
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	ports, err := m.ForwardPorts()
	if err != nil {
		t.Fatal(err)
	}
	if query != "is:pr is:open label:forwardport label:conflict mentions:me" {
		t.Fatalf("query %q", query)
	}
	if len(ports) != 1 {
		t.Fatalf("ports %+v", ports)
	}
	p := ports[0]
	if p.URL != "https://github.com/odoo/odoo/pull/9" || p.Branch != "saas-19.1-x-fw" || p.Base != "saas-19.1" || !slices.Equal(p.Files, []string{"addons/point_of_sale/a.py", "addons/pos/b.js"}) {
		t.Fatalf("port %+v", p)
	}
}

// Videos are played from a local server, private by a secret in its paths, with range requests.
func TestReviewVideosAreServedLocallyWithRanges(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "media")
	writeFile(t, filepath.Join(outputsPath(w), "total.webm"), "0123456789")
	writeFile(t, filepath.Join(outputsPath(w), "notes.txt"), "text")
	address, err := m.MediaAddress()
	if err != nil || !strings.HasPrefix(address, "http://127.0.0.1:") {
		t.Fatalf("address %q %v", address, err)
	}
	if again, _ := m.MediaAddress(); again != address {
		t.Fatal("a second server")
	}
	get := func(url, ranges string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		if ranges != "" {
			req.Header.Set("Range", ranges)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := get(address+"/review-file/"+w.ID+"/total.webm", "bytes=2-4"); code != http.StatusPartialContent || body != "234" {
		t.Fatalf("range: %d %q", code, body)
	}
	root := strings.TrimSuffix(address, address[strings.LastIndex(address, "/"):])
	for _, url := range []string{root + "/review-file/" + w.ID + "/total.webm", address + "/review-file/" + w.ID + "/notes.txt", address + "/review-file/nope/total.webm"} {
		if code, _ := get(url, ""); code != http.StatusNotFound {
			t.Fatalf("%s: %d", url, code)
		}
	}
}

func TestAllFindingsAreShownInOneMessage(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "show-all")
	writeFile(t, findingsPath(w), `{"findings": [{"repo": "community", "file": "a.py", "line": 3, "severity": "high", "title": "Wrong total", "detail": "d1"},
		{"repo": "enterprise", "file": "b.js", "severity": "low", "title": "Bad label", "detail": "d2", "suggestion": "rename"}]}`)
	result, _ := m.SelfReview(w.ID)
	a, b := result.Findings[0], result.Findings[1]
	if _, err := m.ShowFindings(w.ID, nil, "video", ""); err == nil {
		t.Fatal("no finding accepted")
	}
	if _, err := m.ShowFindings(w.ID, []string{a.ID, "nope"}, "video", ""); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown finding: %v", err)
	}
	if _, err := m.ShowFindings(w.ID, []string{a.ID, b.ID}, "video", ""); err == nil || !strings.Contains(err.Error(), "start Odoo") {
		t.Fatalf("without a server: %v", err)
	}
	prompt := findingsPrompt(w, []Finding{a, b}, "a short video (.webm)", "use a table", 8069)
	for _, want := range []string{"Show these 2 findings", "1. Finding (high) at community/a.py:3: Wrong total", "2. Finding (low) at enterprise/b.js: Bad label", "Suggested fix: rename",
		"Its proof file: " + proofPath(w, a.ID), "Its proof file: " + proofPath(w, b.ID), "before going to the next one", "does not stop the next findings", "The user adds: use a table"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt misses %q:\n%s", want, prompt)
		}
	}
	if one := findingPrompt(w, a, "a screenshot", "", 8069); !strings.Contains(one, "Show one finding") || !strings.Contains(one, "try no other finding") || strings.Contains(one, "1. Finding") {
		t.Fatalf("single prompt:\n%s", one)
	}
}
