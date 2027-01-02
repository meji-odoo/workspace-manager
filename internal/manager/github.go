package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// githubAPI is GitHub's API; tests point it to a local server.
var githubAPI = "https://api.github.com"

// githubGit is where pull requests are fetched from, as githubGit + "odoo/odoo.git"; tests use a local folder.
var githubGit = "https://github.com/"

var githubClient = &http.Client{Timeout: 30 * time.Second}

// PRComment is one comment of a pull request: in a review thread, a review's summary, or the conversation.
type PRComment struct {
	Author, Body, URL, Created string
	// State is the verdict of a review summary (APPROVED, CHANGES_REQUESTED, COMMENTED), else empty.
	State string
}

// PRThread is a review thread on a line of the diff.
type PRThread struct {
	Path, DiffHunk     string
	Line               int
	Resolved, Outdated bool
	Comments           []PRComment
}

// PRComments is what reviewers wrote on one pull request of the workspace.
type PRComments struct {
	Repo, URL, Title, State, Branch string
	Number                          int
	Threads                         []PRThread
	Comments                        []PRComment
}

// botLogins are accounts whose messages are not review comments: merge bot, forward-port bot, runbot.
var botLogins = map[string]bool{"robodoo": true, "fw-bot": true, "c3podoo": true}

var githubRemote = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// githubRepo is the owner/name of a remote URL on GitHub, or "".
func githubRepo(remote string) string {
	if match := githubRemote.FindStringSubmatch(strings.TrimSpace(remote)); match != nil {
		return match[1]
	}
	return ""
}

func cleanToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	for _, r := range token {
		if r <= ' ' || r > '~' {
			return "", errors.New("the GitHub token has unexpected characters")
		}
	}
	return token, nil
}

// github sends one request to GitHub's API with the token and decodes the answer.
func github(ctx context.Context, token, method, path string, body any, into any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, githubAPI+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := githubClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return errors.New("GitHub refused the token: it may be expired or wrong. Set it again in Settings › GitHub")
	case res.StatusCode >= 300:
		var problem struct{ Message string }
		_ = json.Unmarshal(data, &problem)
		if problem.Message == "" {
			problem.Message = res.Status
		}
		return fmt.Errorf("GitHub: %s", problem.Message)
	}
	return json.Unmarshal(data, into)
}

const prCommentsQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){
title url state headRefName
reviewThreads(first:100){nodes{isResolved isOutdated path line originalLine comments(first:50){nodes{author{__typename login} body url createdAt diffHunk}}}}
reviews(first:100){nodes{author{__typename login} body state url submittedAt}}
comments(first:100){nodes{author{__typename login} body url createdAt}}}}}`

type ghAuthor struct {
	Typename string `json:"__typename"`
	Login    string
}

// human is false for bots and for comments without text.
func human(a *ghAuthor, body string) bool {
	return strings.TrimSpace(body) != "" && (a == nil || (a.Typename != "Bot" && !botLogins[strings.ToLower(a.Login)]))
}

func login(a *ghAuthor) string {
	if a == nil {
		return "ghost"
	}
	return a.Login
}

// pullComments reads the review threads, review summaries and conversation of one pull request.
func pullComments(ctx context.Context, token, repo string, number int) (PRComments, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var answer struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					Title, URL, State, HeadRefName string
					ReviewThreads                  struct {
						Nodes []struct {
							IsResolved, IsOutdated bool
							Path                   string
							Line, OriginalLine     int
							Comments               struct {
								Nodes []struct {
									Author                         *ghAuthor
									Body, URL, CreatedAt, DiffHunk string
								}
							}
						}
					}
					Reviews struct {
						Nodes []struct {
							Author                        *ghAuthor
							Body, State, URL, SubmittedAt string
						}
					}
					Comments struct {
						Nodes []struct {
							Author               *ghAuthor
							Body, URL, CreatedAt string
						}
					}
				}
			}
		}
		Errors []struct{ Message string }
	}
	query := map[string]any{"query": prCommentsQuery, "variables": map[string]any{"owner": owner, "name": name, "number": number}}
	if err := github(ctx, token, http.MethodPost, "/graphql", query, &answer); err != nil {
		return PRComments{}, err
	}
	if len(answer.Errors) > 0 {
		return PRComments{}, fmt.Errorf("GitHub: %s", answer.Errors[0].Message)
	}
	pr := answer.Data.Repository.PullRequest
	if pr == nil {
		return PRComments{}, fmt.Errorf("pull request %s#%d not found", repo, number)
	}
	result := PRComments{Repo: repo, Number: number, URL: pr.URL, Title: pr.Title, State: pr.State, Branch: pr.HeadRefName, Threads: []PRThread{}, Comments: []PRComment{}}
	for _, t := range pr.ReviewThreads.Nodes {
		thread := PRThread{Path: t.Path, Line: t.Line, Resolved: t.IsResolved, Outdated: t.IsOutdated, Comments: []PRComment{}}
		if thread.Line == 0 {
			thread.Line = t.OriginalLine
		}
		for _, c := range t.Comments.Nodes {
			if thread.DiffHunk == "" {
				thread.DiffHunk = c.DiffHunk
			}
			if human(c.Author, c.Body) {
				thread.Comments = append(thread.Comments, PRComment{Author: login(c.Author), Body: c.Body, URL: c.URL, Created: c.CreatedAt})
			}
		}
		if len(thread.Comments) > 0 {
			result.Threads = append(result.Threads, thread)
		}
	}
	for _, r := range pr.Reviews.Nodes {
		if human(r.Author, r.Body) {
			result.Comments = append(result.Comments, PRComment{Author: login(r.Author), Body: r.Body, URL: r.URL, Created: r.SubmittedAt, State: r.State})
		}
	}
	for _, c := range pr.Comments.Nodes {
		if human(c.Author, c.Body) {
			result.Comments = append(result.Comments, PRComment{Author: login(c.Author), Body: c.Body, URL: c.URL, Created: c.CreatedAt})
		}
	}
	sort.SliceStable(result.Comments, func(i, j int) bool { return result.Comments[i].Created < result.Comments[j].Created })
	return result, nil
}

// PullRequestComments reads what reviewers wrote on the workspace's pull requests: the linked one, and
// the pull requests of each repository's current branch, found by branch name.
func (m *Manager) PullRequestComments(id string) ([]PRComments, error) {
	w, err := m.workspace(id)
	if err != nil {
		return nil, err
	}
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	if s.GitHubToken == "" {
		return nil, errors.New("set a GitHub token in Settings › GitHub to read the pull request comments")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	type pull struct {
		repo   string
		number int
	}
	var pulls []pull
	var linked pull
	branches := map[string]bool{}
	seen := map[pull]bool{}
	add := func(p pull) {
		if !seen[p] {
			seen[p] = true
			pulls = append(pulls, p)
		}
	}
	if w.PR != "" {
		if repo, num, err := pullURL(w.PR); err == nil {
			n, _ := strconv.Atoi(num)
			linked = pull{repo, n}
			add(linked)
		}
	}
	for _, r := range w.Repos {
		branch, _ := git(ctx, r.Path, "branch", "--show-current")
		remote := ""
		if r.Remote != "" {
			remote, _ = git(ctx, r.Path, "remote", "get-url", r.Remote)
		}
		repo := githubRepo(remote)
		branch = strings.TrimSpace(branch)
		if repo == "" || branch == "" || branch == r.Base || branch == w.Base {
			continue
		}
		branches[branch] = true
		var found struct {
			Items []struct {
				Number int
			}
		}
		q := url.Values{"q": {fmt.Sprintf("repo:%s is:pr head:%s", repo, branch)}, "sort": {"updated"}, "per_page": {"5"}}
		if err = github(ctx, s.GitHubToken, http.MethodGet, "/search/issues?"+q.Encode(), nil, &found); err != nil {
			return nil, err
		}
		for _, item := range found.Items {
			add(pull{repo, item.Number})
		}
	}
	if len(pulls) == 0 {
		return nil, errors.New("no pull request found for the branches of this workspace")
	}
	result := []PRComments{}
	for _, p := range pulls {
		comments, err := pullComments(ctx, s.GitHubToken, p.repo, p.number)
		if err != nil {
			return nil, err
		}
		// Search matches branch names loosely: keep only the pull requests of this workspace's branches.
		if p != linked && !branches[comments.Branch] {
			continue
		}
		result = append(result, comments)
	}
	return result, nil
}
