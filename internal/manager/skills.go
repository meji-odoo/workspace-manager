package manager

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Skill is a Claude skill: a folder with a SKILL.md whose front matter gives its name and description.
// Only folders of your own in ~/.claude/skills are Editable: links there point to a kit or to Odoo's
// community skills, which are changed in their own repository.
type Skill struct {
	Name, Description, Source, Path, Target string
	Editable                                bool
}

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func personalSkills() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "skills")
}

// skillFolders are the places Claude finds skills: yours, the project's next to the Odoo clones, and
// the ones shipped with Community.
func skillFolders(s Settings) [][2]string {
	project := filepath.Dir(s.Community)
	return [][2]string{
		{"personal", personalSkills()},
		{"project", filepath.Join(project, ".claude", "skills")},
		{"community", filepath.Join(s.Community, "skills")},
	}
}

// frontMatter reads name and description from the --- block at the top of a SKILL.md.
func frontMatter(path string) (name, description string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	if !lines.Scan() || strings.TrimSpace(lines.Text()) != "---" {
		return "", ""
	}
	for lines.Scan() {
		line := lines.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		key, value, found := strings.Cut(line, ":")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if found && key == "name" {
			name = value
		} else if found && key == "description" {
			description = value
		}
	}
	return name, description
}

// Skills lists every skill once (a link and its target are the same skill), sorted by name.
func (m *Manager) Skills() ([]Skill, error) {
	s, err := m.settings()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	skills := []Skill{}
	for _, folder := range skillFolders(s) {
		entries, err := os.ReadDir(folder[1])
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(folder[1], e.Name())
			target, err := filepath.EvalSymlinks(dir)
			if err != nil || seen[target] {
				continue
			}
			file := filepath.Join(target, "SKILL.md")
			if _, err = os.Stat(file); err != nil {
				continue
			}
			seen[target] = true
			name, description := frontMatter(file)
			if name == "" {
				name = e.Name()
			}
			skill := Skill{Name: name, Description: description, Source: folder[0], Path: filepath.Join(dir, "SKILL.md")}
			if target != dir {
				skill.Target = target
			}
			skill.Editable = folder[0] == "personal" && skill.Target == ""
			skills = append(skills, skill)
		}
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills, nil
}

// knownSkill finds a listed skill by the path of its SKILL.md, so no other file can be read or changed.
func (m *Manager) knownSkill(path string) (Skill, error) {
	skills, err := m.Skills()
	if err != nil {
		return Skill{}, err
	}
	for _, skill := range skills {
		if skill.Path == path {
			return skill, nil
		}
	}
	return Skill{}, errors.New("unknown skill")
}

// SkillText returns the SKILL.md of a listed skill.
func (m *Manager) SkillText(path string) (string, error) {
	if _, err := m.knownSkill(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// SaveSkill writes ~/.claude/skills/<name>/SKILL.md, creating the skill when it does not exist. The
// front matter must give the same name, as Claude finds skills by it.
func (m *Manager) SaveSkill(name, text string) (Skill, error) {
	if !skillName.MatchString(name) {
		return Skill{}, errors.New("a skill name uses lowercase letters, digits and dashes, like pos-review")
	}
	dir := filepath.Join(personalSkills(), name)
	if info, err := os.Lstat(dir); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.IsDir()) {
		return Skill{}, fmt.Errorf("%s is a link to another folder: change it there", name)
	}
	if err := os.MkdirAll(personalSkills(), 0700); err != nil {
		return Skill{}, err
	}
	file := filepath.Join(dir, "SKILL.md")
	tmp := filepath.Join(personalSkills(), "."+name+".SKILL.md.tmp")
	if err := os.WriteFile(tmp, []byte(text), 0600); err != nil {
		return Skill{}, err
	}
	front, _ := frontMatter(tmp)
	if front != name {
		os.Remove(tmp)
		return Skill{}, fmt.Errorf("start the text with a front matter block giving name: %s", name)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		os.Remove(tmp)
		return Skill{}, err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return Skill{}, err
	}
	return m.knownSkill(file)
}

// DeleteSkill removes a skill folder of your own from ~/.claude/skills.
func (m *Manager) DeleteSkill(path string) error {
	skill, err := m.knownSkill(path)
	if err != nil {
		return err
	}
	if !skill.Editable {
		return errors.New("only your own skills in ~/.claude/skills can be deleted")
	}
	dir := filepath.Dir(path)
	if filepath.Dir(dir) != personalSkills() {
		return errors.New("unknown skill")
	}
	return os.RemoveAll(dir)
}
