package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNewerComparesReleaseVersions(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.4.0", "0.3.0", true},
		{"v0.10.0", "0.9.9", true},
		{"1.0.0", "0.99.99", true},
		{"0.3.0", "0.3.0", false},
		{"0.2.9", "0.3.0", false},
		{"0.4.0", "dev", false},
		{"0.4", "0.3.0", false},
	} {
		if got := newer(c.latest, c.current); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestLatestReleaseFollowsTheLatestRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v9.0.0", http.StatusFound)
	})
	mux.HandleFunc("/api/v9.0.0", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"body":"notes","published_at":"2026-12-22T00:00:00Z"}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	oldReleases, oldAPI, oldVersion := releasesURL, apiURL, Version
	releasesURL, apiURL, Version = server.URL+"/releases", server.URL+"/api/", "0.3.0"
	defer func() { releasesURL, apiURL, Version = oldReleases, oldAPI, oldVersion }()
	u, err := latestRelease(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !u.Available || u.Latest != "9.0.0" || u.Notes != "notes" || u.URL != server.URL+"/releases/tag/v9.0.0" ||
		u.pkg != server.URL+"/releases/download/v9.0.0/odoo-workspace-manager_9.0.0_"+runtime.GOARCH+".deb" ||
		u.sums != server.URL+"/releases/download/v9.0.0/SHA256SUMS" {
		t.Fatalf("unexpected update: %+v", u)
	}
	if u.Installable {
		t.Fatal("a test binary is not the packaged one, so it cannot be updated in place")
	}
	// Without the API (rate limited), the update is still found, only without notes.
	apiURL = server.URL + "/missing/"
	if u, err = latestRelease(context.Background()); err != nil || !u.Available || u.Notes != "" {
		t.Fatalf("update not found without the API: %+v %v", u, err)
	}
}

func TestChecksumMatchesTheListedPackage(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "odoo-workspace-manager_9.0.0_amd64.deb")
	if err := os.WriteFile(pkg, []byte("package"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("package"))
	sums := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sums, []byte("abc  ./other.deb\n"+hex.EncodeToString(sum[:])+"  ./odoo-workspace-manager_9.0.0_amd64.deb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want, err := checksum(sums, filepath.Base(pkg))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fileSHA256(pkg); err != nil || got != want {
		t.Fatalf("checksum mismatch: %s %s %v", got, want, err)
	}
	if _, err := checksum(sums, "missing.deb"); err == nil {
		t.Fatal("an unlisted package must not pass")
	}
}
