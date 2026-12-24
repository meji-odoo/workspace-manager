package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeOdoo answers /web/session/authenticate as Odoo does: a session cookie and the user id, or an error.
func fakeOdoo(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Params map[string]string `json:"params"`
		}
		if r.URL.Path != "/web/session/authenticate" || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&call) != nil {
			http.NotFound(w, r)
			return
		}
		if call.Params["db"] != "wm_pos" || call.Params["login"] != "admin" || call.Params["password"] != "admin" {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":200,"message":"Odoo Server Error","data":{"name":"odoo.exceptions.AccessDenied","message":"Access Denied"}}}`))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "s3ss10n", Path: "/"})
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":null,"result":{"uid":2,"db":"wm_pos"}}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestOdooSessionLogsInAsAdmin(t *testing.T) {
	odoo := fakeOdoo(t)
	session, err := odooSession(context.Background(), odoo.URL, "wm_pos", "admin", "admin")
	if err != nil || session != "s3ss10n" {
		t.Fatalf("session %q, %v", session, err)
	}
	if _, err = odooSession(context.Background(), odoo.URL, "wm_pos", "admin", "wrong"); err == nil || err.Error() != "Access Denied" {
		t.Fatalf("a wrong password gave %v", err)
	}
}

func TestHandoffSetsTheSessionCookieOnce(t *testing.T) {
	link, err := handoff("s3ss10n", "http://localhost:8069/web?debug=assets")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link, "http://localhost:") {
		t.Fatalf("link %q is not on localhost", link)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	link = strings.Replace(link, "localhost", "127.0.0.1", 1)
	res, err := client.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "http://localhost:8069/web?debug=assets" {
		t.Fatalf("status %d, location %q", res.StatusCode, res.Header.Get("Location"))
	}
	cookies := res.Cookies()
	if len(cookies) != 1 || cookies[0].Name != "session_id" || cookies[0].Value != "s3ss10n" || cookies[0].Path != "/" || !cookies[0].HttpOnly {
		t.Fatalf("cookies %v", cookies)
	}
	// The link works once: the server then stops, or answers 404 to a request already on its way.
	if res, err = client.Get(link); err == nil {
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("second visit gave %d", res.StatusCode)
		}
	}
}

func TestDiskUsageMeasuresEveryWorkspaceFolder(t *testing.T) {
	m, _, _ := fixture(t)
	w := createFixture(t, m, "disk-usage")
	if err := os.WriteFile(filepath.Join(w.Path, "big"), make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	usage, err := m.DiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].ID != w.ID || usage[0].Folder < 1<<20 {
		t.Fatalf("usage %+v", usage)
	}
	if usage[0].Database != -1 {
		t.Fatalf("a workspace without database got size %d", usage[0].Database)
	}
}
