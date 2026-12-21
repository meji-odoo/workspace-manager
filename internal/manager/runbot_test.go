package manager

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestRunbotMapping(t *testing.T) {
	for path, want := range map[string]string{
		"/runbot/build/123":                           "build/123",
		"/runbot/batch/123/build/456?tab=logs#bottom": "build/456",
		"/runbot/batch/123":                           "batch/123",
		"/runbot/tests/error/123":                     "error/123",
	} {
		kind, id, err := runbotTarget("https://runbot.odoo.com" + path)
		if err != nil || kind+"/"+id != want {
			t.Errorf("%s: %s/%s %v", path, kind, id, err)
		}
	}
	for _, link := range []string{"https://example.com/runbot/build/123", "http://runbot.odoo.com/runbot/build/123", "https://runbot.odoo.com/runbot/build/oops"} {
		if _, _, err := runbotTarget(link); err == nil {
			t.Errorf("accepted %s", link)
		}
	}
}
func TestRunbotReport(t *testing.T) {
	responses := map[string]string{
		"/runbot/api/build/2": `[{"id":2,"parent_id":1,"global_result":"ko","children":[{"id":3,"logs":[{"canonical_tag":"/web:Test.test_js","message":"AssertionError: wrong value"}]}]}]`,
		"/runbot/api/build/1": `[{"id":1,"commits":[{"sha":"older"}]}]`,
		"/runbot/api/error/5": `[{"id":5,"last_seen_build_id":2}]`,
	}
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "runbot.odoo.com" || req.URL.Query().Get("logs") != "errors" {
			t.Fatalf("unexpected API request: %s", req.URL)
		}
		if body, ok := responses[req.URL.Path]; ok {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		return &http.Response{StatusCode: 503, Status: "503 unavailable", Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	r, err := report(context.Background(), client, "https://runbot.odoo.com/runbot/batch/4/build/2", "current")
	if err != nil || r.Parent == nil || r.CommitVerification != "Current PR head not present" {
		t.Fatalf("%+v %v", r, err)
	}
	children, ok := r.Record["children"].([]any)
	if !ok || len(children) != 1 {
		t.Fatalf("missing children: %+v", r)
	}
	r, err = report(context.Background(), client, "https://runbot.odoo.com/runbot/error/5", "")
	if err != nil || r.RelatedBuild == nil {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = report(context.Background(), client, "https://runbot.odoo.com/runbot/build/999", ""); err == nil {
		t.Fatal("API outage accepted")
	}
}
