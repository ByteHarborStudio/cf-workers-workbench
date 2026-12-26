package release

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testScope = Scope{Account: strings.Repeat("a", 32), Worker: "workbench-r04-lab"}
var testToken = strings.Repeat("x", 32)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fakeCloud struct {
	t            *testing.T
	active       Deployment
	catalog      []Version
	writes       int
	fail         string
	badHealth    bool
	split        bool
	duplicate    bool
	revoke       bool
	arrayResults bool
	runtime      string
	scripts      map[string]string
}

func cloud(t *testing.T) *fakeCloud {
	return &fakeCloud{t: t, active: Deployment{newID(), newID()}, scripts: map[string]string{}}
}
func (f *fakeCloud) adapter() *CloudAdapter {
	a, e := NewCloudAdapter(testScope, testToken)
	if e != nil {
		f.t.Fatal(e)
	}
	a.http.Transport = transport(f.request)
	return a
}
func (f *fakeCloud) request(r *http.Request) (*http.Response, error) {
	t := f.t
	res := func(value any) *http.Response {
		b, _ := json.Marshal(value)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b))), Header: make(http.Header)}
	}
	ok := func(x any) (*http.Response, error) { return res(map[string]any{"success": true, "result": x}), nil }
	if r.URL.Host == testScope.Worker+".example.workers.dev" {
		if r.Header.Get("Authorization") != "" || r.Method != "GET" {
			t.Fatal("credential sent to worker")
		}
		marker := ""
		for _, v := range f.catalog {
			if v.ID == f.active.Version {
				marker = v.Marker
			}
		}
		if f.badHealth {
			marker = "wrong"
		}
		if f.runtime != "" {
			return actualWorkerResponse(t, r.Context(), f.runtime, f.scripts[f.active.Version], r.URL.RequestURI())
		}
		return res(map[string]any{"ok": true, "marker": marker}), nil
	}
	if r.URL.Host != "api.cloudflare.com" || r.Header.Get("Authorization") != "Bearer "+testToken {
		t.Fatal("unexpected API destination")
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4/accounts/"+testScope.Account)
	if r.Method == "POST" {
		f.writes++
	}
	switch {
	case path == "/workers/subdomain" && r.Method == "GET":
		return ok(map[string]string{"subdomain": "example"})
	case path == "/workers/scripts/"+testScope.Worker+"/deployments":
		if r.Method == "GET" {
			p := 100
			if f.split {
				p = 50
			}
			items := []any{map[string]any{"id": f.active.ID, "versions": []any{map[string]any{"version_id": f.active.Version, "percentage": p}}}}
			if f.arrayResults {
				return ok(items)
			}
			return ok(map[string]any{"deployments": items})
		}
		var b struct {
			Strategy string
			Versions []struct {
				ID         string `json:"version_id"`
				Percentage int
			}
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || b.Strategy != "percentage" || len(b.Versions) != 1 || b.Versions[0].Percentage != 100 {
			t.Fatal("invalid deployment body")
		}
		f.active = Deployment{ID: newID(), Version: b.Versions[0].ID}
		if f.fail == "activate" {
			return nil, errors.New("lost acknowledgement")
		}
		return ok(map[string]string{"id": f.active.ID})
	case path == "/workers/scripts/"+testScope.Worker+"/versions":
		if r.Method == "GET" {
			items := []any{}
			for _, v := range f.catalog {
				item := map[string]any{"id": v.ID, "annotations": map[string]string{"workers/tag": "r04-" + v.Marker}}
				items = append(items, item)
				if f.duplicate {
					items = append(items, item)
				}
			}
			if f.arrayResults {
				return ok(items)
			}
			return ok(map[string]any{"items": items})
		}
		if r.URL.Query().Get("bindings_inherit") != "strict" {
			t.Fatal("unsafe binding inheritance")
		}
		kind, props, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || kind != "multipart/form-data" {
			t.Fatal("bad multipart")
		}
		reader := multipart.NewReader(r.Body, props["boundary"])
		parts := map[string]string{}
		for {
			p, e := reader.NextPart()
			if e == io.EOF {
				break
			}
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(p)
			if e != nil {
				t.Fatal(e)
			}
			parts[p.FormName()] = string(b)
		}
		var meta struct {
			Main        string `json:"main_module"`
			Annotations map[string]string
		}
		if json.Unmarshal([]byte(parts["metadata"]), &meta) != nil || meta.Main != "worker.js" || len(parts) != 2 {
			t.Fatal("wrong upload metadata")
		}
		marker := strings.TrimPrefix(meta.Annotations["workers/tag"], "r04-")
		if !uuid.MatchString(marker) || !strings.Contains(parts["worker.js"], marker) {
			t.Fatal("wrong health marker")
		}
		if f.fail == "before_upload" {
			return nil, errors.New("request interrupted")
		}
		v := Version{ID: newID(), Marker: marker}
		f.catalog = append(f.catalog, v)
		f.scripts[v.ID] = parts["worker.js"]
		if f.fail == "upload" {
			return nil, errors.New("lost acknowledgement")
		}
		return ok(map[string]string{"id": v.ID})
	}
	t.Fatalf("unexpected route %s %s", r.Method, path)
	return nil, errors.New("unexpected")
}
func open(t *testing.T, path string, f *fakeCloud) (*Controller, *SQLiteStore) {
	t.Helper()
	s, e := Open(path, testScope)
	if e != nil {
		t.Fatal(e)
	}
	c, e := New(testScope, f.adapter(), s, func(_ context.Context, scope Scope) (Evidence, error) {
		return Evidence{Scope: scope, WriteVerified: !(f.revoke && f.writes > 0), CostConfirmed: true, Isolated: true, Expires: time.Now().Add(time.Minute)}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return c, s
}

var ctx = context.Background()

func plan(t *testing.T, c *Controller, op, target string) *Plan {
	t.Helper()
	s, e := c.Plan(ctx, op, target)
	if e != nil || s.Plan == nil {
		t.Fatalf("plan: %+v %v", s, e)
	}
	return s.Plan
}
func deploy(t *testing.T, c *Controller) (State, error) {
	t.Helper()
	p := plan(t, c, "deploy", "")
	return c.Execute(ctx, p.ID, p.Digest)
}
func status(t *testing.T, s State, want string) {
	t.Helper()
	if s.Task == nil || s.Task.Status != want {
		t.Fatalf("status: %+v expected %s", s.Task, want)
	}
}
func TestPublishUpdateRollback(t *testing.T) {
	f := cloud(t)
	c, store := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer store.Close()
	a, e := deploy(t, c)
	if e != nil {
		t.Fatal(e)
	}
	status(t, a, "verified")
	v := a.Task.Version
	b, e := deploy(t, c)
	if e != nil {
		t.Fatal(e)
	}
	status(t, b, "verified")
	if b.Task.Version == v {
		t.Fatal("version reused")
	}
	p := plan(t, c, "rollback", v)
	r, e := c.Execute(ctx, p.ID, p.Digest)
	if e != nil {
		t.Fatal(e)
	}
	status(t, r, "verified")
	if f.active.Version != v || f.writes != 5 || len(f.catalog) != 2 {
		t.Fatal("incorrect rollback")
	}
}
func TestOfficialArrayResultsRecovery(t *testing.T) {
	f := cloud(t)
	f.arrayResults = true
	f.fail = "upload"
	c, s := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s.Close()
	a, e := deploy(t, c)
	if e == nil {
		t.Fatal("uncertain upload accepted")
	}
	status(t, a, "recovery_required")
	b, e := c.Reconcile(ctx)
	if e != nil {
		t.Fatal(e)
	}
	status(t, b, "cancelled")
	if f.writes != 1 {
		t.Fatal("replayed upload")
	}
}
func TestPlanTamperBaselineAndSplit(t *testing.T) {
	f := cloud(t)
	c, s := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s.Close()
	p := plan(t, c, "deploy", "")
	if _, e := c.Execute(ctx, p.ID, "invalid"); e == nil {
		t.Fatal("tampered plan accepted")
	}
	f.active = Deployment{newID(), newID()}
	if _, e := c.Execute(ctx, p.ID, p.Digest); e == nil {
		t.Fatal("changed baseline accepted")
	}
	f.split = true
	if _, e := c.Plan(ctx, "deploy", ""); e == nil {
		t.Fatal("split deployment accepted")
	}
	if f.writes != 0 {
		t.Fatal("unexpected write")
	}
}
func TestRecoveryAcrossRestart(t *testing.T) {
	for _, mode := range []string{"upload", "activate", "before_upload"} {
		t.Run(mode, func(t *testing.T) {
			f := cloud(t)
			f.fail = mode
			path := filepath.Join(t.TempDir(), "release.sqlite")
			c, s := open(t, path, f)
			a, e := deploy(t, c)
			if e == nil {
				t.Fatal("uncertain result not reported")
			}
			status(t, a, "recovery_required")
			s.Close()
			writes := f.writes
			c, s = open(t, path, f)
			defer s.Close()
			r, e := c.Reconcile(ctx)
			if e != nil {
				t.Fatal(e)
			}
			want := "cancelled"
			if mode == "activate" {
				want = "verified"
			}
			if mode == "before_upload" {
				want = "recovery_required"
			}
			status(t, r, want)
			if f.writes != writes {
				t.Fatal("recovery reissued write")
			}
		})
	}
}
func TestHealthAndRevokedEvidence(t *testing.T) {
	f := cloud(t)
	c, s := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s.Close()
	f.badHealth = true
	a, e := deploy(t, c)
	if e != nil {
		t.Fatal(e)
	}
	status(t, a, "verification_pending")
	if _, e = c.Plan(ctx, "deploy", ""); e == nil {
		t.Fatal("pending verification allowed new release")
	}
	f.badHealth = false
	r, e := c.Reconcile(ctx)
	if e != nil {
		t.Fatal(e)
	}
	status(t, r, "verified")
	if f.writes != 2 {
		t.Fatal("repeated write")
	}
	f = cloud(t)
	f.revoke = true
	c2, s2 := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s2.Close()
	a, e = deploy(t, c2)
	if e == nil {
		t.Fatal("revoked evidence accepted")
	}
	status(t, a, "conflict")
	if f.writes != 1 {
		t.Fatal("activation after revocation")
	}
}
func TestInvalidScopeAmbiguousMarkerAndLock(t *testing.T) {
	f := cloud(t)
	path := filepath.Join(t.TempDir(), "release.sqlite")
	c, s := open(t, path, f)
	defer s.Close()
	if _, e := Open(path, Scope{Account: strings.Repeat("b", 32), Worker: testScope.Worker}); e == nil {
		t.Fatal("cross-account store accepted")
	}
	other, otherStore := open(t, path, f)
	defer otherStore.Close()
	unlock, e := s.Lock(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = other.Plan(ctx, "deploy", ""); e == nil {
		unlock()
		t.Fatal("concurrent writer accepted")
	}
	unlock()
	f.fail = "upload"
	a, e := deploy(t, c)
	if e == nil {
		t.Fatal("lost acknowledgement accepted")
	}
	status(t, a, "recovery_required")
	f.duplicate = true
	r, e := c.Reconcile(ctx)
	if e != nil {
		t.Fatal(e)
	}
	status(t, r, "recovery_required")
	if f.writes != 1 {
		t.Fatal("ambiguous version activated")
	}
}
