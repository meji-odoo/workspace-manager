package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func withDB(s Settings, w Workspace) Settings {
	if p := w.DatabaseProfile; p != nil {
		s.DBHost = p.Host
		s.DBPort = p.Port
		s.DBUser = p.User
	}
	return s
}

func pgArgs(s Settings) []string {
	var args []string
	for _, p := range [][2]string{{"--host", s.DBHost}, {"--port", s.DBPort}, {"--username", s.DBUser}} {
		if p[1] != "" {
			args = append(args, p[0]+"="+p[1])
		}
	}
	return append(args, "--no-password")
}
func pg(ctx context.Context, s Settings, program string, args ...string) (string, error) {
	return command(ctx, "", program, append(pgArgs(s), args...)...)
}
func copyStore(src, dst string) error {
	if _, err := os.Lstat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := filepath.WalkDir(src, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return errors.New("filestore contains a non-regular file")
		}
		return nil
	}); err != nil {
		return err
	}
	return os.CopyFS(dst, os.DirFS(src))
}
func filestore(w Workspace) string { return filepath.Join(w.Path, "data", "filestore", w.Database) }
func (m *Manager) prepareDB(ctx context.Context, s Settings, w *Workspace) error {
	s = withDB(s, *w)
	switch w.DBMode {
	case "skip":
		return nil
	case "existing":
		_, err := pg(ctx, s, "psql", "-X", "--dbname="+w.Database, "-Atc", "SELECT 1")
		return err
	}
	var args []string
	if w.DBMode == "template" {
		if !dbPattern.MatchString(w.DBSource) {
			return errors.New("invalid template database name")
		}
		state, err := m.Snapshot()
		if err != nil {
			return err
		}
		for _, src := range state.Workspaces {
			if src.Database != w.DBSource || src.ID == w.ID || withDB(s, src).DBHost != s.DBHost || withDB(s, src).DBPort != s.DBPort {
				continue
			}
			if m.active(src.ID) {
				return errors.New("stop the source workspace before copying its database")
			}
			if err := copyStore(filestore(src), filestore(*w)); err != nil {
				return err
			}
			break
		}
		args = append(args, "--template="+w.DBSource)
	}
	if w.DBMode == "restore" && !filepath.IsAbs(w.DBSource) {
		return errors.New("backup directory must be absolute")
	}
	if _, err := pg(ctx, s, "createdb", append(args, "--", w.Database)...); err != nil {
		return err
	}
	w.DBManaged = true
	if err := m.save("workspace", w.ID, *w); err != nil {
		return err
	}
	if w.DBMode == "restore" {
		if _, err := pg(ctx, s, "pg_restore", "--exit-on-error", "--single-transaction", "--no-owner", "--dbname="+w.Database, "--", filepath.Join(w.DBSource, "database.dump")); err != nil {
			return err
		}
		return copyStore(filepath.Join(w.DBSource, "filestore"), filestore(*w))
	}
	return nil
}
func (m *Manager) Database(id, action, path, confirmation string) (string, error) {
	m.mutation.Lock()
	defer m.mutation.Unlock()
	w, err := m.workspace(id)
	if err != nil {
		return "", err
	}
	s, err := m.settings()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s = withDB(s, w)
	if !dbPattern.MatchString(w.Database) {
		return "", errors.New("invalid database name")
	}
	switch action {
	case "info":
		return pg(ctx, s, "psql", "-X", "--dbname="+w.Database, "-Atc", "SELECT pg_size_pretty(pg_database_size(current_database())) || ' · ' || (SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()) || ' other connections'")
	case "backup":
		if m.active(id) {
			return "", errors.New("close workspace processes before backing up the database and filestore")
		}
		if !filepath.IsAbs(path) {
			return "", errors.New("backup destination must be an absolute path")
		}
		if err = os.Mkdir(path, 0700); err != nil {
			return "", err
		}
		if _, err = pg(ctx, s, "pg_dump", "--format=custom", "--file="+filepath.Join(path, "database.dump"), "--dbname="+w.Database); err != nil {
			return "", err
		}
		return path, copyStore(filestore(w), filepath.Join(path, "filestore"))
	case "drop":
		// At once: the server and the job using the database are stopped, and --force closes the
		// other connections (psql, a debugger).
		for _, kind := range []string{"server", "job"} {
			if err = m.Stop(id, kind); err != nil {
				return "", fmt.Errorf("stop the %s before dropping the database: %w", kind, err)
			}
		}
		if _, err = pg(ctx, s, "dropdb", "--if-exists", "--force", "--", w.Database); err != nil {
			return "", err
		}
		w.DBManaged = false
		return "Database dropped. Its filestore is still on disk.", m.save("workspace", id, w)
	default:
		return "", fmt.Errorf("unknown database action %q", strings.TrimSpace(action))
	}
}
