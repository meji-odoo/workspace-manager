package manager

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
