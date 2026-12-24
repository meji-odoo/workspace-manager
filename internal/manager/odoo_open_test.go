package manager

import "testing"

func TestOdooURLAddsTheDebugMode(t *testing.T) {
	for debug, want := range map[string]string{
		"":       "http://localhost:8069",
		"1":      "http://localhost:8069/web?debug=1",
		"assets": "http://localhost:8069/web?debug=assets",
		"tests":  "http://localhost:8069/web?debug=tests",
	} {
		if got := odooURL(8069, debug); got != want {
			t.Errorf("debug %q: %s, want %s", debug, got, want)
		}
	}
	if err := (&Manager{}).OpenOdoo("x", "assets;rm"); err == nil {
		t.Fatal("unknown debug mode accepted")
	}
}
