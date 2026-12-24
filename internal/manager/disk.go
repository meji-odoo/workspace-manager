package manager

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Usage is the disk space of one workspace, in bytes: its folder (worktrees, filestore, logs) and its
// database. Database is -1 when the database does not exist or could not be measured.
type Usage struct {
	ID               string
	Folder, Database int64
}

// folderSize is the space a folder takes on disk, as du counts it (hard links once, sparse files as used).
func folderSize(ctx context.Context, path string) int64 {
	if path == "" {
		return 0
	}
	// du still prints the total when some files cannot be read, and exits with an error: keep the total.
	out, _ := exec.CommandContext(ctx, "du", "-sk", "--one-file-system", path).Output()
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0
	}
	kib, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0
	}
	return kib * 1024
}

// databaseSizes lists every database of one PostgreSQL server with its size.
func databaseSizes(ctx context.Context, s Settings) map[string]int64 {
	sizes := map[string]int64{}
	out, err := pg(ctx, s, "psql", "-X", "--dbname=postgres", "-AtF", "\t", "-c", "SELECT datname, pg_database_size(datname) FROM pg_database WHERE datallowconn")
	if err != nil {
		return sizes
	}
	for _, line := range strings.Split(out, "\n") {
		name, size, found := strings.Cut(strings.TrimSpace(line), "\t")
		if n, err := strconv.ParseInt(size, 10, 64); found && err == nil {
			sizes[name] = n
		}
	}
	return sizes
}

// DiskUsage measures every workspace, archived ones included. Folders are measured in parallel; each
// PostgreSQL server is asked once for the size of all its databases.
func (m *Manager) DiskUsage() ([]Usage, error) {
	state, err := m.Snapshot()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	servers := map[[3]string]map[string]int64{}
	for _, w := range state.Workspaces {
		s := withDB(state.Settings, w)
		key := [3]string{s.DBHost, s.DBPort, s.DBUser}
		if _, done := servers[key]; !done {
			servers[key] = databaseSizes(ctx, s)
		}
	}
	usage := make([]Usage, len(state.Workspaces))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, w := range state.Workspaces {
		s := withDB(state.Settings, w)
		db, found := servers[[3]string{s.DBHost, s.DBPort, s.DBUser}][w.Database]
		if !found {
			db = -1
		}
		usage[i] = Usage{ID: w.ID, Database: db}
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			usage[i].Folder = folderSize(ctx, w.Path)
		}()
	}
	wg.Wait()
	return usage, nil
}
