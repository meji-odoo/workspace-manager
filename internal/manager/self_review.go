package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Finding is one remark of a self review, written by Claude into the workspace's findings file.
type Finding struct {
	ID, Repo, File, Severity, Title, Detail, Suggestion string
	Line                                                int
	// Proof is what Claude saw when it tried the finding on the running Odoo, if it did.
	Proof *Proof
}

// Proof is the outcome of showing a finding on screen: a result, a note, and the pictures or videos
// Claude made, as names of files in the review's outputs folder.
type Proof struct {
	Result, Note, Updated string
	Files                 []string
}

// SelfReviewResult is what the findings file holds: Ready once Claude has written it.
type SelfReviewResult struct {
	Ready    bool
	Updated  string
	Findings []Finding
}

var severities = map[string]bool{"critical": true, "high": true, "medium": true, "low": true}

func findingsPath(w Workspace) string { return filepath.Join(w.Path, "review", "self-review.json") }
func outputsPath(w Workspace) string  { return filepath.Join(w.Path, "review", "outputs") }
func proofPath(w Workspace, finding string) string {
	return filepath.Join(w.Path, "review", "proof-"+finding+".json")
}

// proofResults are the outcomes a proof can have; anything else counts as the last one.
var proofResults = []string{"Reproduced", "Not reproduced", "Could not run"}

// mediaTypes are the files of the outputs folder that the window shows.
var mediaTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".webm": "video/webm", ".mp4": "video/mp4"}

// StartSelfReview removes the previous findings and returns the instructions for Claude: review the
// changes of every repository since its base with the chosen skills, change no code, and write the
// findings as JSON. The window starts a review conversation of its own with them.
func (m *Manager) StartSelfReview(id string, skills []string) (string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	if len(skills) == 0 {
		return "", errors.New("choose at least one skill")
	}
	known, err := m.Skills()
	if err != nil {
		return "", err
	}
	for _, name := range skills {
		found := false
		for _, skill := range known {
			found = found || skill.Name == name
		}
		if !found {
			return "", fmt.Errorf("unknown skill %q", name)
		}
	}
	file := findingsPath(w)
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return "", err
	}
	if err = os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var repos []string
	for _, r := range w.Repos {
		base := r.Base
		if base == "" {
			base = w.Base
		}
		repos = append(repos, fmt.Sprintf("- %s in %s: the commits since `git merge-base HEAD %s`, and the uncommitted changes", r.Name, r.Path, base))
	}
	return strings.Join([]string{
		"Self review of the changes in this workspace, before others review them.",
		"",
		"Use these skills: " + strings.Join(skills, ", ") + ".",
		"Review only what this branch changes:",
		strings.Join(repos, "\n"),
		"",
		"Do not change any code or file, except the findings file below.",
		"Write the findings to " + file + " as JSON, exactly in this shape (an empty list when there is nothing to report):",
		`{"findings": [{"repo": "community", "file": "addons/point_of_sale/models/pos_order.py", "line": 42, "severity": "critical|high|medium|low", "title": "One line", "detail": "What is wrong and why", "suggestion": "How to fix it"}]}`,
		"File paths are relative to the repository. Run git from inside each repository (cd into it first).",
		"Then say: Self review written.",
	}, "\n"), nil
}

// SelfReview reads the findings file of the workspace.
func (m *Manager) SelfReview(id string) (SelfReviewResult, error) {
	w, err := m.workspace(id)
	if err != nil {
		return SelfReviewResult{}, err
	}
	file := findingsPath(w)
	info, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return SelfReviewResult{}, nil
	}
	if err != nil {
		return SelfReviewResult{}, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return SelfReviewResult{}, err
	}
	var raw struct{ Findings []map[string]any }
	if err = json.Unmarshal(data, &raw); err != nil {
		// Claude may still be writing it.
		return SelfReviewResult{}, nil
	}
	result := SelfReviewResult{Ready: true, Updated: info.ModTime().Format(time.RFC3339), Findings: []Finding{}}
	for _, f := range raw.Findings {
		text := func(key string) string { v, _ := f[key].(string); return strings.TrimSpace(v) }
		line, _ := f["line"].(float64)
		finding := Finding{Repo: text("repo"), File: text("file"), Line: int(line), Severity: strings.ToLower(text("severity")), Title: text("title"), Detail: text("detail"), Suggestion: text("suggestion")}
		if !severities[finding.Severity] {
			finding.Severity = "medium"
		}
		if finding.Title == "" && finding.Detail == "" {
			continue
		}
		sum := sha256.Sum256([]byte(finding.Repo + "\n" + finding.File + "\n" + finding.Title + "\n" + finding.Detail))
		finding.ID = hex.EncodeToString(sum[:8])
		finding.Proof = readProof(w, finding.ID)
		result.Findings = append(result.Findings, finding)
	}
	return result, nil
}

// readProof reads the proof file of a finding, keeping only the outcome it knows and media files that exist.
func readProof(w Workspace, finding string) *Proof {
	file := proofPath(w, finding)
	info, err := os.Stat(file)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var raw struct {
		Result, Note string
		Files        []string
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	proof := &Proof{Result: proofResults[len(proofResults)-1], Note: strings.TrimSpace(raw.Note), Updated: info.ModTime().Format(time.RFC3339), Files: []string{}}
	for _, result := range proofResults {
		if strings.EqualFold(strings.TrimSpace(raw.Result), result) {
			proof.Result = result
		}
	}
	for _, name := range raw.Files {
		name = filepath.Base(name)
		if _, err := outputFile(w, name); err == nil && len(proof.Files) < 12 {
			proof.Files = append(proof.Files, name)
		}
	}
	return proof
}

// outputFile is the path of a picture or video in the review's outputs folder.
func outputFile(w Workspace, name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || mediaTypes[strings.ToLower(filepath.Ext(name))] == "" {
		return "", errors.New("not a picture or video of the review")
	}
	file := filepath.Join(outputsPath(w), name)
	if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("file not found")
	}
	return file, nil
}

// ReviewFile is the path of a picture or video of a workspace's self review, for the window to show.
func (m *Manager) ReviewFile(id, name string) (string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	return outputFile(w, name)
}

// OpenReviewOutput opens a picture or video of the self review with the desktop's program, or the
// outputs folder when name is empty, so files can be dragged into a GitHub comment.
func (m *Manager) OpenReviewOutput(id, name string) error {
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	target := outputsPath(w)
	if name != "" {
		if target, err = outputFile(w, name); err != nil {
			return err
		}
	} else if err = os.MkdirAll(target, 0700); err != nil {
		return err
	}
	c := exec.Command("xdg-open", target)
	if err = c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// ShowFinding returns the instructions for Claude to show one finding on the workspace's running Odoo,
// with a screenshot or a video (kind "image", "video" or "" to let Claude choose), and removes the
// finding's previous proof.
func (m *Manager) ShowFinding(id, finding, kind, note string) (string, error) {
	return m.ShowFindings(id, []string{finding}, kind, note)
}

// ShowFindings is ShowFinding for several findings at once, in one message: Claude shows them one after
// the other, and writes each proof as soon as that finding is done.
func (m *Manager) ShowFindings(id string, findings []string, kind, note string) (string, error) {
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	want := map[string]string{"image": "a screenshot", "video": "a short video (.webm)", "": "a screenshot when one screen shows it, otherwise a short video (.webm)"}[kind]
	if want == "" {
		return "", errors.New("unknown kind of proof")
	}
	if len(findings) == 0 {
		return "", errors.New("choose at least one finding")
	}
	result, err := m.SelfReview(id)
	if err != nil {
		return "", err
	}
	var chosen []Finding
	for _, finding := range findings {
		i := slices.IndexFunc(result.Findings, func(f Finding) bool { return f.ID == finding })
		if i < 0 {
			return "", errors.New("finding not found; run the self review again")
		}
		if !slices.ContainsFunc(chosen, func(f Finding) bool { return f.ID == finding }) {
			chosen = append(chosen, result.Findings[i])
		}
	}
	status := m.ServerStatus(id, "server")
	if !status.Running {
		return "", errors.New("start Odoo first: Claude shows the finding on the running server")
	}
	port := status.HTTP
	if port == 0 {
		port = w.HTTP
	}
	if err = os.MkdirAll(outputsPath(w), 0700); err != nil {
		return "", err
	}
	for _, f := range chosen {
		if err = os.Remove(proofPath(w, f.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return findingsPrompt(w, chosen, want, note, port), nil
}

// findingPrompt asks Claude to show finding f on the Odoo at port and to write its proof.
func findingPrompt(w Workspace, f Finding, want, note string, port int) string {
	return findingsPrompt(w, []Finding{f}, want, note, port)
}

// findingsPrompt asks Claude to show findings on the Odoo at port, one after the other, and to write
// the proof of each.
func findingsPrompt(w Workspace, findings []Finding, want, note string, port int) string {
	many := len(findings) > 1
	lines := []string{"Show one finding of the self review on the running Odoo, and make " + want + " of it.", ""}
	if many {
		lines = []string{fmt.Sprintf("Show these %d findings of the self review on the running Odoo, one after the other, and make %s of each.", len(findings), want), ""}
	}
	for i, f := range findings {
		location := f.Repo + "/" + f.File
		if f.Line > 0 {
			location += fmt.Sprintf(":%d", f.Line)
		}
		title := "Finding"
		if many {
			title = fmt.Sprintf("%d. Finding", i+1)
		}
		lines = append(lines, title+" ("+f.Severity+") at "+location+": "+f.Title, f.Detail)
		if f.Suggestion != "" {
			lines = append(lines, "Suggested fix: "+f.Suggestion)
		}
		if many {
			lines = append(lines, "Its proof file: "+proofPath(w, f.ID), "")
		}
	}
	if note = strings.Join(strings.Fields(note), " "); note != "" {
		lines = append(lines, "", "The user adds: "+note)
	}
	lines = append(lines, "",
		fmt.Sprintf("Odoo runs at http://localhost:%d with the database %s; sign in with admin / admin. Do not start, stop or restart it.", port, w.Database),
		"Do the steps in the browser as a user would, with Python Playwright from "+w.Python+" and the installed Google Chrome (channel=\"chrome\", headless, with --disable-dev-shm-usage).",
		"For a video, use record_video_dir and a viewport of 1280x720; if Playwright asks for ffmpeg, run `"+w.Python+" -m playwright install ffmpeg` once. Keep the video short: only the steps that show the problem.",
		"Check the real values. Never edit the page to make a problem look true. Where the problem shows, mark it with a red box and a one-line caption with the actual and the expected result. Look at each picture yourself before you finish.",
	)
	proof := `{"result": "` + strings.Join(proofResults, "|") + `", "note": "one or two plain sentences: what happened, or what stopped you", "files": ["file name in the outputs folder"]}`
	if many {
		lines = append(lines,
			"Do not change any code. Each finding gets its own files: one finding's video never shows another one.",
			"Save the final files in "+outputsPath(w)+" with new names (do not replace older files). As soon as a finding is done, write its proof file as JSON, before going to the next one:",
			proof,
			"A failed step or a server error is Could not run, never Not reproduced; it does not stop the next findings. When all are done, say: Proofs written.",
		)
	} else {
		lines = append(lines,
			"Do not change any code, and try no other finding.",
			"Save the final files in "+outputsPath(w)+" with new names (do not replace older files). Then write "+proofPath(w, findings[0].ID)+" as JSON:",
			proof,
			"A failed step or a server error is Could not run, never Not reproduced. Then say: Proof written.",
		)
	}
	return strings.Join(lines, "\n")
}
