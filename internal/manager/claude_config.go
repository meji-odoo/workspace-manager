package manager

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// claudeDir is Claude's configuration folder, where it keeps its conversations.
func claudeDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// claudeConfig is the file where Claude keeps its per-folder answers, such as imports allowed.
func claudeConfig() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

// allowClaudeImports answers yes, for the workspace folder, to the question Claude asks the first time
// a CLAUDE.md there imports files from outside it (such as the AGENTS.md of the folder above).
// Every other key of the file is kept as it is.
func allowClaudeImports(path string) error {
	file := claudeConfig()
	config := map[string]json.RawMessage{}
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(data) > 0 {
		if err = json.Unmarshal(data, &config); err != nil {
			return errors.New("cannot read " + file + ": " + err.Error())
		}
	}
	projects := map[string]map[string]json.RawMessage{}
	if raw := config["projects"]; len(raw) > 0 {
		if err = json.Unmarshal(raw, &projects); err != nil {
			return errors.New("cannot read the projects of " + file + ": " + err.Error())
		}
	}
	project := projects[path]
	if string(project["hasClaudeMdExternalIncludesApproved"]) == "true" {
		return nil
	}
	if project == nil {
		project = map[string]json.RawMessage{}
	}
	project["hasClaudeMdExternalIncludesApproved"] = json.RawMessage("true")
	project["hasClaudeMdExternalIncludesWarningShown"] = json.RawMessage("true")
	projects[path] = project
	if config["projects"], err = json.Marshal(projects); err != nil {
		return err
	}
	if data, err = json.MarshalIndent(config, "", "  "); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if stat, err := os.Stat(file); err == nil {
		mode = stat.Mode().Perm()
	}
	// Written next to the file and renamed over it, so Claude never reads half a file.
	tmp, err := os.CreateTemp(filepath.Dir(file), ".claude.json.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(mode)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

var nonAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]`)

// DeleteConversation removes a Claude conversation from a workspace and deletes its transcript.
// The conversation must not be open.
func (m *Manager) DeleteConversation(id, conversation string) error {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return err
	}
	at := slices.Index(w.Conversations, conversation)
	if at < 0 {
		return errors.New("conversation does not belong to this workspace")
	}
	m.mu.Lock()
	for _, t := range m.terminals {
		if t.conversation == conversation {
			m.mu.Unlock()
			return errors.New("end the conversation before deleting it")
		}
	}
	m.mu.Unlock()
	// Claude keeps a conversation in projects/<folder, every other character as "-">/<id>.jsonl,
	// with a folder of the same name for its larger tool results.
	transcripts := filepath.Join(claudeDir(), "projects", nonAlphanumeric.ReplaceAllString(w.Path, "-"))
	if err = os.Remove(filepath.Join(transcripts, conversation+".jsonl")); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = os.RemoveAll(filepath.Join(transcripts, conversation)); err != nil {
		return err
	}
	w.Conversations = slices.Delete(w.Conversations, at, at+1)
	return m.save("workspace", id, w)
}
