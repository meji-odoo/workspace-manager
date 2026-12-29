package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Finding is one remark of a self review, written by Claude into the workspace's findings file.
type Finding struct {
	ID, Repo, File, Severity, Title, Detail, Suggestion string
	Line                                                int
}

// SelfReviewResult is what the findings file holds: Ready once Claude has written it.
type SelfReviewResult struct {
	Ready    bool
	Updated  string
	Findings []Finding
}

var severities = map[string]bool{"critical": true, "high": true, "medium": true, "low": true}

func findingsPath(w Workspace) string { return filepath.Join(w.Path, "review", "self-review.json") }

// StartSelfReview removes the previous findings and returns the instructions for Claude: review the
// changes of every repository since its base with the chosen skills, change no code, and write the
// findings as JSON. The window sends them to the workspace's Claude conversation.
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
		"File paths are relative to the repository. Then say: Self review written.",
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
		result.Findings = append(result.Findings, finding)
	}
	return result, nil
}
