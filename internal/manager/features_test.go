package manager

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSkill(t *testing.T, dir, name, description string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: " + description + "\n---\n\nBody\n"
	if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsListsEachSkillOnceAndEditsOnlyYourOwn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, s, _ := fixture(t)
	personal := personalSkills()
	writeSkill(t, personal, "my-review", "My checks")
	writeSkill(t, filepath.Join(s.Community, "skills"), "odoo-review", "Odoo review")
	// A link in ~/.claude/skills to a community skill is the same skill, and read-only.
	if err := os.Symlink(filepath.Join(s.Community, "skills", "odoo-review"), filepath.Join(personal, "odoo-review")); err != nil {
		t.Fatal(err)
	}
	skills, err := m.Skills()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Name != "my-review" || !skills[0].Editable || skills[0].Description != "My checks" ||
		skills[1].Name != "odoo-review" || skills[1].Editable || skills[1].Target == "" {
		t.Fatalf("skills %+v", skills)
	}
	if _, err = m.SkillText("/etc/passwd"); err == nil {
		t.Fatal("a file outside the skills was read")
	}
	if _, err = m.SaveSkill("odoo-review", "---\nname: odoo-review\n---\n"); err == nil {
		t.Fatal("a linked skill was overwritten")
	}
	if _, err = m.SaveSkill("pos-check", "---\nname: other\n---\n"); err == nil {
		t.Fatal("a front matter with another name was saved")
	}
	if _, err = m.SaveSkill("../escape", "---\nname: ../escape\n---\n"); err == nil {
		t.Fatal("a path was accepted as a skill name")
	}
	created, err := m.SaveSkill("pos-check", "---\nname: pos-check\ndescription: POS checks\n---\n\nCheck the POS.\n")
	if err != nil || !created.Editable || created.Description != "POS checks" {
		t.Fatalf("created %+v, %v", created, err)
	}
	if err = m.DeleteSkill(skills[1].Path); err == nil {
		t.Fatal("a linked skill was deleted")
	}
	if err = m.DeleteSkill(created.Path); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Dir(created.Path)); !os.IsNotExist(err) {
		t.Fatal("the skill folder is still there")
	}
}

func TestSelfReviewAsksForFindingsAndReadsThem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _, _ := fixture(t)
	writeSkill(t, personalSkills(), "my-review", "My checks")
	w := createFixture(t, m, "self-review")
	if _, err := m.StartSelfReview(w.ID, []string{"unknown"}); err == nil {
		t.Fatal("an unknown skill was accepted")
	}
	prompt, err := m.StartSelfReview(w.ID, []string{"my-review"})
	if err != nil {
		t.Fatal(err)
	}
	file := findingsPath(w)
	for _, want := range []string{"my-review", file, "git merge-base HEAD 19.0", "Do not change any code"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt misses %q:\n%s", want, prompt)
		}
	}
	if result, _ := m.SelfReview(w.ID); result.Ready {
		t.Fatal("ready before Claude wrote anything")
	}
	if err = os.WriteFile(file, []byte(`{"findings": [
		{"repo": "community", "file": "a.py", "line": 3, "severity": "HIGH", "title": "Missing check", "detail": "d", "suggestion": "s"},
		{"repo": "community", "file": "b.py", "severity": "odd", "title": "Odd severity"},
		{"repo": "community"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := m.SelfReview(w.ID)
	if err != nil || !result.Ready || len(result.Findings) != 2 {
		t.Fatalf("result %+v, %v", result, err)
	}
	if f := result.Findings[0]; f.Severity != "high" || f.Line != 3 || f.ID == "" || result.Findings[1].Severity != "medium" {
		t.Fatalf("findings %+v", result.Findings)
	}
}

func TestAppearanceIsCheckedAndThePictureKept(t *testing.T) {
	m, s, _ := fixture(t)
	s.Accent, s.Background, s.BackgroundStrength = "#1D4F91", "graph", 90
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	saved, _ := m.settings()
	if saved.Accent != "#1d4f91" || saved.Background != "graph" || saved.BackgroundStrength != 40 {
		t.Fatalf("saved %q %q %d", saved.Accent, saved.Background, saved.BackgroundStrength)
	}
	for _, bad := range []Settings{{Accent: "red"}, {Background: "url(x)"}} {
		bad.Root, bad.Community, bad.Python = s.Root, s.Community, s.Python
		if err := m.SaveSettings(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if picture, _ := m.Background(); picture != "" {
		t.Fatal("a picture before any was saved")
	}
	if err := m.SaveBackground("data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("not a picture"))); err == nil {
		t.Fatal("a file that is not a picture was saved")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	if err := m.SaveBackground(url); err != nil {
		t.Fatal(err)
	}
	if picture, err := m.Background(); err != nil || picture != url {
		t.Fatalf("picture %.40q, %v", picture, err)
	}
}

func TestFindingProofsAreReadAndTheirFilesServed(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "self-review-proof")
	if err := os.MkdirAll(outputsPath(w), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(findingsPath(w), []byte(`{"findings": [{"repo": "community", "file": "a.py", "line": 3, "severity": "high", "title": "Wrong total", "detail": "d"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	result, _ := m.SelfReview(w.ID)
	f := result.Findings[0]
	if f.Proof != nil {
		t.Fatal("a proof before Claude wrote one")
	}
	if _, err := m.ShowFinding(w.ID, f.ID, "video", ""); err == nil || !strings.Contains(err.Error(), "start Odoo") {
		t.Fatalf("showed a finding without a server: %v", err)
	}
	if _, err := m.ShowFinding(w.ID, "nope", "video", ""); err == nil {
		t.Fatal("showed an unknown finding")
	}
	prompt := findingPrompt(w, f, "a short video (.webm)", "use a  table", 8069)
	for _, want := range []string{"http://localhost:8069", w.Database, "Wrong total", "community/a.py:3", "The user adds: use a table", outputsPath(w), proofPath(w, f.ID), "record_video_dir"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt misses %q:\n%s", want, prompt)
		}
	}
	for name, data := range map[string]string{"total.webm": "video", "notes.txt": "text", ".hidden.png": "x"} {
		if err := os.WriteFile(filepath.Join(outputsPath(w), name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(outputsPath(w), "link.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proofPath(w, f.ID), []byte(`{"result": "reproduced", "note": " Total is 0. ", "files": ["total.webm", "../../etc/passwd", "notes.txt", "missing.png", "link.png"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	result, _ = m.SelfReview(w.ID)
	p := result.Findings[0].Proof
	if p == nil || p.Result != "Reproduced" || p.Note != "Total is 0." || len(p.Files) != 1 || p.Files[0] != "total.webm" {
		t.Fatalf("proof %+v", p)
	}
	if file, err := m.ReviewFile(w.ID, "total.webm"); err != nil || file != filepath.Join(outputsPath(w), "total.webm") {
		t.Fatalf("file %q, %v", file, err)
	}
	for _, bad := range []string{"../self-review.json", "notes.txt", ".hidden.png", "link.png", ""} {
		if _, err := m.ReviewFile(w.ID, bad); err == nil {
			t.Fatalf("served %q", bad)
		}
	}
	if err := os.WriteFile(proofPath(w, f.ID), []byte(`{"result": "maybe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if result, _ = m.SelfReview(w.ID); result.Findings[0].Proof.Result != "Could not run" {
		t.Fatalf("unknown result kept: %+v", result.Findings[0].Proof)
	}
}

func TestReviewConversationIsSeparateAndReadOnlyByDefault(t *testing.T) {
	m, s, _ := fixture(t)
	record := filepath.Join(t.TempDir(), "args")
	s.Claude = filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(s.Claude, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+record+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	w := createFixture(t, m, "review-conversation")
	info, err := m.Terminal(w.ID, "review", "", "review it")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for len(data) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		data, _ = os.ReadFile(record)
	}
	args := string(data)
	for _, want := range []string{"--session-id\n" + info.Conversation + "\n", "Write(./review/**)", "Bash(git diff:*)", "--\nreview it\n"} {
		if !strings.Contains(args, want) {
			t.Fatalf("arguments miss %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "Bash(git commit") || strings.Contains(args, "Bash(git push") {
		t.Fatalf("review may change git:\n%s", args)
	}
	if got, _ := m.workspace(w.ID); len(got.Conversations) != 0 {
		t.Fatalf("review listed with the workspace's conversations: %v", got.Conversations)
	}
}

func TestPullRequestCommentsAreReadFromGitHub(t *testing.T) {
	m, s, _ := fixture(t)
	w := createFixture(t, m, "task-comments")
	// The Community clone's base remote is on GitHub.
	runGit(t, w.Repos[0].Path, "remote", "set-url", w.Repos[0].Remote, "git@github.com:odoo/odoo.git")
	if _, err := m.PullRequestComments(w.ID); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("read without a token: %v", err)
	}
	var searched []string
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/search/issues":
			searched = append(searched, r.URL.Query().Get("q"))
			_, _ = rw.Write([]byte(`{"items": [{"number": 7}, {"number": 8}]}`))
		case "/graphql":
			var q struct{ Variables struct{ Number int } }
			_ = json.NewDecoder(r.Body).Decode(&q)
			branch := "task-comments"
			if q.Variables.Number == 8 {
				branch = "task-comments-other"
			}
			_, _ = fmt.Fprintf(rw, `{"data": {"repository": {"pullRequest": {"title": "T", "url": "https://github.com/odoo/odoo/pull/%d", "state": "OPEN", "headRefName": %q,
				"reviewThreads": {"nodes": [
					{"isResolved": false, "isOutdated": false, "path": "a.py", "line": 0, "originalLine": 4, "comments": {"nodes": [{"author": {"__typename": "User", "login": "rev"}, "body": "Use sudo here?", "url": "u", "createdAt": "2026-01-01T00:00:00Z", "diffHunk": "@@ x"}]}},
					{"isResolved": true, "isOutdated": true, "path": "b.py", "line": 2, "comments": {"nodes": [{"author": {"__typename": "Bot", "login": "x"}, "body": "bot"}]}}]},
				"reviews": {"nodes": [{"author": {"__typename": "User", "login": "rev"}, "body": "Some changes", "state": "CHANGES_REQUESTED", "submittedAt": "2026-01-02T00:00:00Z"}, {"author": {"login": "rev"}, "body": "", "state": "COMMENTED"}]},
				"comments": {"nodes": [{"author": {"__typename": "User", "login": "robodoo"}, "body": "r+"}, {"author": {"__typename": "User", "login": "me"}, "body": "Done", "createdAt": "2026-01-03T00:00:00Z"}]}}}}}`, q.Variables.Number, branch)
		default:
			http.NotFound(rw, r)
		}
	}))
	defer server.Close()
	old := githubAPI
	githubAPI = server.URL
	defer func() { githubAPI = old }()
	s.GitHubToken = " tok "
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	pulls, err := m.PullRequestComments(w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(searched) != 1 || searched[0] != "repo:odoo/odoo is:pr head:task-comments" {
		t.Fatalf("searched %q", searched)
	}
	// Pull request 8 has another branch, which the search also matched.
	if len(pulls) != 1 || pulls[0].Number != 7 || pulls[0].Repo != "odoo/odoo" {
		t.Fatalf("pulls %+v", pulls)
	}
	p := pulls[0]
	if len(p.Threads) != 1 || p.Threads[0].Line != 4 || p.Threads[0].DiffHunk != "@@ x" || p.Threads[0].Comments[0].Author != "rev" {
		t.Fatalf("threads %+v", p.Threads)
	}
	if len(p.Comments) != 2 || p.Comments[0].State != "CHANGES_REQUESTED" || p.Comments[1].Body != "Done" {
		t.Fatalf("comments %+v", p.Comments)
	}
	s.GitHubToken = "bad"
	_ = m.SaveSettings(s)
	if _, err = m.PullRequestComments(w.ID); err == nil || !strings.Contains(err.Error(), "refused the token") {
		t.Fatalf("bad token: %v", err)
	}
	s.GitHubToken = "a b"
	if err = m.SaveSettings(s); err == nil {
		t.Fatal("a token with a space was saved")
	}
}

func TestGitHubRepositoriesFromRemotes(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:odoo/odoo.git":           "odoo/odoo",
		"https://github.com/odoo/enterprise.git": "odoo/enterprise",
		"https://github.com/odoo-dev/odoo":       "odoo-dev/odoo",
		"ssh://git@github.com/odoo/upgrade.git":  "odoo/upgrade",
		"https://gitlab.com/odoo/odoo.git":       "",
		"/home/me/odoo":                          "",
	} {
		if got := githubRepo(remote); got != want {
			t.Errorf("%s: got %q, want %q", remote, got, want)
		}
	}
}

func TestClaudeTerminalFollowsTheConversationSwitchedTo(t *testing.T) {
	m, s, _ := fixture(t)
	record := filepath.Join(t.TempDir(), "args")
	s.Claude = filepath.Join(t.TempDir(), "claude")
	// Like Claude with the session hook: says its first conversation, then another one after /resume.
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + record + "\n" +
		"echo '{\"session_id\": \"'\"$(echo \"$@\" | sed 's/.*--session-id \\([^ ]*\\).*/\\1/')\"'\", \"source\": \"startup\"}' > \"$OWM_SESSION_FILE\"\n" +
		"sleep 2\necho '{\"session_id\": \"11111111-2222-3333-4444-555555555555\", \"source\": \"resume\"}' > \"$OWM_SESSION_FILE\"\nexec sleep 30\n"
	if err := os.WriteFile(s.Claude, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	events := make(chan TerminalInfo, 4)
	m.emit = func(name string, v any) {
		if info, ok := v.(TerminalInfo); ok && name == "conversation" {
			events <- info
		}
	}
	w := createFixture(t, m, "follow-conversation")
	info, err := m.Terminal(w.ID, "claude", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.TerminalClose(info.Key)
	select {
	case got := <-events:
		if got.Key != info.Key || got.Conversation != "11111111-2222-3333-4444-555555555555" {
			t.Fatalf("event %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the switch was not noticed")
	}
	data, _ := os.ReadFile(record)
	if !strings.Contains(string(data), "--settings\n"+sessionHook+"\n") {
		t.Fatalf("no session hook in:\n%s", data)
	}
	got, _ := m.workspace(w.ID)
	if len(got.Conversations) != 2 || got.Conversations[0] != info.Conversation || got.Conversations[1] != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("conversations %v", got.Conversations)
	}
	// The one in use cannot be deleted; the one left can.
	if err = m.DeleteConversation(w.ID, "11111111-2222-3333-4444-555555555555"); err == nil {
		t.Fatal("deleted the open conversation")
	}
	if err = m.DeleteConversation(w.ID, info.Conversation); err != nil {
		t.Fatal(err)
	}
}

func TestSessionHookWritesWhatClaudeSays(t *testing.T) {
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal([]byte(sessionHook), &settings); err != nil {
		t.Fatal(err)
	}
	hook := settings.Hooks["SessionStart"][0].Hooks[0]
	file := filepath.Join(t.TempDir(), "session.json")
	c := exec.Command("sh", "-c", hook.Command)
	c.Env = append(os.Environ(), "OWM_SESSION_FILE="+file)
	c.Stdin = strings.NewReader(`{"session_id": "abc12345-x"}`)
	if out, err := c.CombinedOutput(); err != nil || hook.Type != "command" {
		t.Fatalf("%s: %v %s", hook.Type, err, out)
	}
	if data, _ := os.ReadFile(file); string(data) != `{"session_id": "abc12345-x"}` {
		t.Fatalf("wrote %q", data)
	}
}
