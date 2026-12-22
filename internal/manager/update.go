package manager

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Version is the version of this build, set by the Makefile with -ldflags "-X".
var Version = "dev"

// The public release pages. github.com/…/releases/latest redirects to the latest release's tag and the
// assets download from fixed URLs, neither counting against the API's 60 requests an hour per address,
// so the API is only asked for the release notes, which may be missing.
var (
	releasesURL = "https://github.com/meji-odoo/workspace-manager/releases"
	apiURL      = "https://api.github.com/repos/meji-odoo/workspace-manager/releases/tags/"
)

// packagedBinary is where the Debian package installs the program; only that copy is replaced by an update.
const packagedBinary = "/usr/bin/odoo-workspace-manager"

type Update struct {
	Current   string
	Latest    string
	Available bool
	// Installable is false when this copy does not come from the package (a development build),
	// so installing the package would not update it.
	Installable bool
	URL         string
	Notes       string
	Published   string
	pkg, sums   string
}

type release struct {
	Body      string `json:"body"`
	Published string `json:"published_at"`
}

// parseVersion reads "v1.2.3" or "1.2.3"; anything else (such as "dev") is not a release version.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func newer(latest, current string) bool {
	l, okL := parseVersion(latest)
	c, okC := parseVersion(current)
	if !okL || !okC {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

func get(ctx context.Context, client *http.Client, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func latestRelease(ctx context.Context) (Update, error) {
	u := Update{Current: Version}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := get(ctx, noRedirect, releasesURL+"/latest")
	if err != nil {
		return u, err
	}
	res.Body.Close()
	tag := path.Base(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || !strings.Contains(res.Header.Get("Location"), "/releases/tag/") {
		return u, fmt.Errorf("checking for updates: no published release (%s)", res.Status)
	}
	if _, ok := parseVersion(tag); !ok {
		return u, fmt.Errorf("checking for updates: unexpected release tag %q", tag)
	}
	u.Latest = strings.TrimPrefix(tag, "v")
	u.URL = releasesURL + "/tag/" + tag
	u.pkg = fmt.Sprintf("%s/download/%s/odoo-workspace-manager_%s_%s.deb", releasesURL, tag, u.Latest, runtime.GOARCH) // Go and Debian name amd64 and arm64 alike
	u.sums = releasesURL + "/download/" + tag + "/SHA256SUMS"
	u.Available = newer(u.Latest, Version)
	exe, err := os.Executable()
	u.Installable = err == nil && exe == packagedBinary
	if u.Available {
		if res, err := get(ctx, http.DefaultClient, apiURL+tag); err == nil {
			var r release
			if res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&r) == nil {
				u.Notes, u.Published = r.Body, r.Published
			}
			res.Body.Close()
		}
	}
	return u, nil
}

func download(ctx context.Context, raw, file string) error {
	res, err := get(ctx, http.DefaultClient, raw)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", path.Base(raw), res.Status)
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	if _, err = io.Copy(f, io.LimitReader(res.Body, 512<<20)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Version returns the version of this build ("dev" when not built by the Makefile).
func (m *Manager) Version() string { return Version }

// CheckUpdate reports whether a newer release than this build is published.
func (m *Manager) CheckUpdate() (Update, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return latestRelease(ctx)
}

// checksum returns the SHA256 listed for name in a SHA256SUMS file.
func checksum(sums, name string) (string, error) {
	f, err := os.Open(sums)
	if err != nil {
		return "", err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) == 2 && strings.TrimPrefix(filepath.Base(strings.TrimPrefix(fields[1], "*")), "./") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s is not listed in SHA256SUMS", name)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// InstallUpdate downloads the latest package, checks it against the release's SHA256SUMS and installs it
// with apt through pkexec, which asks for the password. The running app keeps its version until restarted.
func (m *Manager) InstallUpdate() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	u, err := latestRelease(ctx)
	if err != nil {
		return "", err
	}
	if !u.Available {
		return "", errors.New("this is already the latest version")
	}
	if !u.Installable {
		return "", errors.New("this copy does not come from the package; download the update from the release page")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "odoo-workspace-manager", "updates")
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := path.Base(u.pkg)
	pkg, sums := filepath.Join(dir, name), filepath.Join(dir, "SHA256SUMS-"+u.Latest)
	m.emit("progress", "Downloading version "+u.Latest+"…")
	defer m.emit("progress", "")
	if err = download(ctx, u.sums, sums); err != nil {
		return "", err
	}
	if err = download(ctx, u.pkg, pkg); err != nil {
		return "", err
	}
	want, err := checksum(sums, name)
	if err != nil {
		return "", err
	}
	if got, err := fileSHA256(pkg); err != nil {
		return "", err
	} else if got != want {
		os.Remove(pkg)
		return "", fmt.Errorf("the downloaded package does not match its checksum (got %s, expected %s)", got, want)
	}
	m.emit("progress", "Installing version "+u.Latest+": enter your password…")
	if _, err := command(ctx, "", "pkexec", "apt-get", "install", "-y", pkg); err != nil {
		return "", fmt.Errorf("installing the update (the package stays in %s): %w", dir, err)
	}
	os.Remove(pkg)
	os.Remove(sums)
	return u.Latest, nil
}
