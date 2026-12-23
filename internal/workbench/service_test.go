package workbench

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type memoryJournal struct{ events map[string][]Event }

func (j *memoryJournal) Record(a, p, k, s string) error {
	j.events[a] = append(j.events[a], Event{Project: p, Kind: k, Status: s})
	return nil
}
func (j *memoryJournal) List(a string) ([]Event, error) { return j.events[a], nil }

func TestReadOnlyFlowAndAccountIsolation(t *testing.T) {
	idA := strings.Repeat("a", 32)
	idB := strings.Repeat("b", 32)
	token := strings.Repeat("x", 32)
	calls := 0
	c := NewClient()
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Host != "api.cloudflare.com" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Fatalf("unexpected request")
		}
		var body string
		path := strings.TrimPrefix(r.URL.Path, "/client/v4")
		switch {
		case path == "/user/tokens/verify":
			body = `{"status":"active"}`
		case path == "/accounts":
			body = fmt.Sprintf(`[{"id":"%s","name":"A"},{"id":"%s","name":"B"}]`, idA, idB)
		case path == "/accounts/"+idA+"/workers/scripts":
			body = `[{"id":"hello-worker","modified_on":"2026"}]`
		case path == "/accounts/"+idA+"/workers/scripts/hello-worker/deployments":
			body = `{"deployments":[{"id":"d1","versions":[{"version_id":"v1","percentage":100}]}]}`
		case path == "/accounts/"+idA+"/workers/scripts/hello-worker/versions":
			body = `{"items":[{"id":"v1","metadata":{"created_on":"2026","source":"api"}}]}`
		case path == "/accounts/"+idA+"/storage/kv/namespaces":
			body = `[{"id":"kv1","title":"test"}]`
		default:
			t.Fatalf("unexpected path %s", path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"result":` + body + `}`)), Header: make(http.Header)}, nil
	})
	j := &memoryJournal{events: map[string][]Event{}}
	s := NewService(context.Background(), c, j)
	if _, e := s.Connect("bad-token"); e == nil || calls != 0 {
		t.Fatal("invalid credentials touched API")
	}
	sess, e := s.Connect(token)
	if e != nil || len(sess.Accounts) != 2 || sess.Account != nil {
		t.Fatalf("multi-account selection: %#v %v", sess, e)
	}
	if _, e = s.ListWorkers(); e == nil {
		t.Fatal("no account selected")
	}
	if _, e = s.SelectAccount(strings.Repeat("c", 32)); e == nil {
		t.Fatal("unscoped account")
	}
	if _, e = s.SelectAccount(idA); e != nil {
		t.Fatal(e)
	}
	list, e := s.ListWorkers()
	if e != nil || !list.Complete || len(list.Items) != 1 {
		t.Fatalf("workers: %#v %v", list, e)
	}
	kv, e := s.ListKV()
	if e != nil || len(kv.Items) != 1 {
		t.Fatal("kv", e)
	}
	p, e := s.Preflight("hello-worker")
	if e != nil || p.CanDeploy || !p.Exists || len(p.Blockers) != 4 || p.Deployment == nil || len(p.Versions) != 1 {
		t.Fatalf("preflight %#v %v", p, e)
	}
	events, e := s.ListEvents()
	if e != nil || len(events) != 1 || events[0].Status != "blocked" {
		t.Fatalf("events %#v %v", events, e)
	}
	if _, e = s.SelectAccount(idB); e != nil {
		t.Fatal(e)
	}
	events, e = s.ListEvents()
	if e != nil || len(events) != 0 {
		t.Fatalf("account leak %#v %v", events, e)
	}
	s.Disconnect()
	if _, e = s.ListWorkers(); e == nil {
		t.Fatal("disconnected call accepted")
	}
}
func TestRejectRedirectAndUnsafeNames(t *testing.T) {
	c := NewClient()
	if c.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("redirect permitted")
	}
	for _, name := range []string{"../hello", "A", "-hello", "hello-", "x/y", "", strings.Repeat("a", 58)} {
		if workerPattern.MatchString(name) {
			t.Fatal("unsafe resource name accepted")
		}
	}
}
func TestOfficialSinglePageAndDeploymentArray(t *testing.T) {
	id := strings.Repeat("a", 32)
	token := strings.Repeat("x", 32)
	calls := 0
	c := NewClient()
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body string
		switch r.URL.Path {
		case "/client/v4/accounts/" + id + "/workers/scripts":
			if r.URL.RawQuery != "" {
				t.Fatal("script list should not send unsupported paging")
			}
			names := make([]string, 60)
			for i := range names {
				names[i] = fmt.Sprintf(`{"id":"worker-%d"}`, i)
			}
			body = "[" + strings.Join(names, ",") + "]"
		case "/client/v4/accounts/" + id + "/workers/scripts/worker-1/deployments":
			body = `[{"id":"d1","versions":[{"version_id":"v1","percentage":100}]}]`
		default:
			t.Fatal("unexpected route", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"result":` + body + `}`)), Header: make(http.Header)}, nil
	})
	r, e := c.workers(context.Background(), token, id)
	if e != nil || !r.Complete || len(r.Items) != 60 || calls != 1 {
		t.Fatalf("%+v %v calls=%d", r, e, calls)
	}
	d, e := c.deployment(context.Background(), token, id, "worker-1")
	if e != nil || d == nil || d.ID != "d1" || len(d.Versions) != 1 {
		t.Fatalf("%+v %v", d, e)
	}
}
