package manager

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// sessionHook is a Claude setting that writes what Claude says when a conversation starts (its
// session_id among it) to the file named by OWM_SESSION_FILE. Claude runs it at start, and after
// /resume or /clear switched the conversation.
const sessionHook = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"cat > \"$OWM_SESSION_FILE\""}]}]}}`

var sessionID = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// followConversation watches what the session hook of a Claude terminal writes, until the terminal
// ends. When Claude is in another conversation than the one the terminal shows, the terminal and
// the workspace's list follow it, and the window is told.
func (m *Manager) followConversation(id, key, file string, t *terminal) {
	defer os.Remove(file)
	seen := ""
	for {
		select {
		case <-t.done:
			return
		case <-time.After(time.Second):
		}
		data, err := os.ReadFile(file)
		if err != nil || string(data) == seen {
			continue
		}
		seen = string(data)
		var hook struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(data, &hook) != nil || !sessionID.MatchString(hook.SessionID) {
			continue
		}
		m.mu.Lock()
		changed := t.conversation != hook.SessionID
		t.conversation = hook.SessionID
		m.mu.Unlock()
		if !changed {
			continue
		}
		m.mutation.Lock()
		w, err := m.workspace(id)
		if err == nil {
			// The conversation in use goes last, where the newest one is.
			if at := slices.Index(w.Conversations, hook.SessionID); at >= 0 {
				w.Conversations = slices.Delete(w.Conversations, at, at+1)
			}
			w.Conversations = append(w.Conversations, hook.SessionID)
			err = m.save("workspace", id, w)
		}
		m.mutation.Unlock()
		if err == nil {
			m.event("conversation", TerminalInfo{Key: key, Kind: "claude", Conversation: hook.SessionID})
		}
	}
}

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
