package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

var account = strings.Repeat("a", 32)
var draftID = strings.Repeat("b", 32)
var ctx = context.Background()

func artifact(rev int64) Artifact {
	source := fmt.Sprintf("export default { fetch(){return new Response('draft %d')} };", rev)
	h := sha256.Sum256([]byte(source))
	return Artifact{ID: draftID, Revision: rev, Source: source, Date: "2026-12-01", Hash: hex.EncodeToString(h[:])}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type fake struct {
	t               *testing.T
	worker          string
	current         Active
	versions        map[string]rawVersion
	writes          []string
	counter         int
	fail            string
	source          string
	endpointEnabled bool
}

func newFake(t *testing.T) *fake { return &fake{t: t, versions: map[string]rawVersion{}} }
func (f *fake) id() string {
	f.counter++
	return fmt.Sprintf("11111111-2222-4333-8444-%012d", f.counter)
}
func (f *fake) client() *Cloud {
	c, e := NewCloud(account, strings.Repeat("x", 32), nil)
	if e != nil {
		f.t.Fatal(e)
	}
	c.http.Transport = transport(f.request)
	return c
}
func (f *fake) request(r *http.Request) (*http.Response, error) {
	t := f.t
	if r.URL.Host != "api.cloudflare.com" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("x", 32) {
		t.Fatal("unexpected destination or token")
	}
	ok := func(v any) (*http.Response, error) {
		b, _ := json.Marshal(map[string]any{"success": true, "result": v})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	}
	if r.URL.Path == "/client/v4/user/tokens/verify" && r.Method == "GET" {
		return ok(map[string]string{"status": "active"})
	}
	base := "/client/v4/accounts/" + account + "/workers/scripts"
	if r.URL.Path == base && r.Method == "GET" {
		rows := []any{}
		if f.worker != "" {
			rows = append(rows, map[string]string{"id": f.worker})
		}
		return ok(rows)
	}
	modernBase := "/client/v4/accounts/" + account + "/workers/workers/"
	modern := strings.HasPrefix(r.URL.Path, modernBase)
	path := strings.TrimPrefix(r.URL.Path, base+"/")
	if modern {
		path = strings.TrimPrefix(r.URL.Path, modernBase)
	}
	pieces := strings.Split(path, "/")
	name := pieces[0]
	if !workerRE.MatchString(name) {
		t.Fatal("non-isolated target")
	}
	if modern && len(pieces) == 1 && r.Method == "GET" && name == f.worker {
		return ok(map[string]any{"name": name, "subdomain": Endpoint{
			URL: "https://" + name + ".fixture-account.workers.dev", Enabled: f.endpointEnabled,
		}})
	}
	if modern && len(pieces) == 1 && r.Method == http.MethodPatch && name == f.worker {
		var body map[string]map[string]bool
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 ||
			len(body["subdomain"]) != 1 || !body["subdomain"]["enabled"] {
			t.Fatal("unexpected workers.dev update payload")
		}
		f.endpointEnabled = true
		f.writes = append(f.writes, "enable_workers_dev")
		return ok(map[string]string{"name": name})
	}
	if r.Method == "PUT" || r.Method == "POST" && len(pieces) == 2 && pieces[1] == "versions" {
		if modern {
			t.Fatal("unexpected write to the version read endpoint")
		}
		create := r.Method == "PUT"
		if create {
			if r.Header.Get("If-None-Match") != "*" || len(pieces) != 1 || f.worker != "" {
				t.Fatal("unsafe create")
			}
			if f.fail == "reject_create" {
				return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"errors":[{"code":10000,"message":"raw error must not reach local state"}],"success":false}`))}, nil
			}
			f.worker = name
			f.writes = append(f.writes, "create")
		} else {
			if f.worker != name || r.URL.Query().Get("bindings_inherit") != "strict" {
				t.Fatal("unsafe upload")
			}
			f.writes = append(f.writes, "upload")
		}
		med, params, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || med != "multipart/form-data" {
			t.Fatal("wrong content type")
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		parts := map[string]string{}
		for {
			p, e := mr.NextPart()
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
			Date        string `json:"compatibility_date"`
			Bindings    []any
			Annotations map[string]string
		}
		if json.Unmarshal([]byte(parts["metadata"]), &meta) != nil || meta.Main != "worker.js" || meta.Date != "2026-12-01" || meta.Bindings == nil || len(meta.Bindings) != 0 || len(parts) != 2 || !markerRE.MatchString(meta.Annotations["workers/tag"]) {
			t.Fatal("bad metadata")
		}
		f.source = parts["worker.js"]
		h := sha256.Sum256([]byte(f.source))
		if meta.Annotations["workers/message"] != "workbench sha256 "+hex.EncodeToString(h[:]) {
			t.Fatal("source hash mismatch")
		}
		v := rawVersion{ID: f.id(), Annotations: meta.Annotations}
		f.versions[v.ID] = v
		if create {
			f.current = Active{ID: f.id(), Version: v.ID}
			if f.fail == "create" {
				return nil, errors.New("lost response")
			}
			return ok(map[string]string{"id": name})
		}
		if f.fail == "upload" {
			return nil, errors.New("lost response")
		}
		return ok(map[string]string{"id": v.ID})
	}
	if f.worker != name {
		t.Fatal("unknown Worker")
	}
	if len(pieces) == 2 && pieces[1] == "deployments" {
		if r.Method == "GET" {
			return ok([]any{map[string]any{"id": f.current.ID, "versions": []any{map[string]any{"version_id": f.current.Version, "percentage": 100}}}})
		}
		f.writes = append(f.writes, "activate")
		var b struct {
			Strategy string
			Versions []struct {
				ID         string `json:"version_id"`
				Percentage int
			}
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || b.Strategy != "percentage" || len(b.Versions) != 1 || b.Versions[0].Percentage != 100 {
			t.Fatal("invalid activation body")
		}
		if _, ok := f.versions[b.Versions[0].ID]; !ok {
			t.Fatal("unknown version activated")
		}
		f.current = Active{ID: f.id(), Version: b.Versions[0].ID}
		if f.fail == "activate" {
			return nil, errors.New("lost activation response")
		}
		return ok(map[string]string{"id": f.current.ID})
	}
	if modern && len(pieces) == 2 && pieces[1] == "versions" && r.Method == "GET" {
		rows := []any{}
		for _, v := range f.versions {
			rows = append(rows, v)
		}
		return ok(rows)
	}
	if modern && len(pieces) == 3 && pieces[1] == "versions" && r.Method == "GET" {
		v, found := f.versions[pieces[2]]
		if !found {
			t.Fatal("version not found")
		}
		return ok(v)
	}
	t.Fatalf("unexpected route %s %s", r.Method, r.URL.Path)
	return nil, errors.New("unexpected route")
}
func open(t *testing.T, p string, f *fake) (Controller, *Store) {
	t.Helper()
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	return Controller{Store: s, API: f.client(), Account: account}, s
}
func prepare(t *testing.T, c Controller, a Artifact, op, target string) *Plan {
	t.Helper()
	s, e := c.Prepare(ctx, a, op, target)
	if e != nil || s.Plan == nil {
		t.Fatalf("prepare %+v %v", s, e)
	}
	return s.Plan
}
func execute(t *testing.T, c Controller, a Artifact, p *Plan) (State, error) {
	t.Helper()
	return c.Execute(ctx, a, p.ID, p.Digest, p.Worker, true)
}
func verified(t *testing.T, s State, e error) {
	t.Helper()
	if e != nil || s.Task == nil || s.Task.Status != "verified" || !workerRE.MatchString(s.Worker) {
		t.Fatalf("not verified %+v %v", s, e)
	}
}
func TestActualRESTContractCreateUpdateRollback(t *testing.T) {
	f := newFake(t)
	c, store := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer store.Close()
	a := artifact(1)
	p := prepare(t, c, a, "create", "")
	if len(f.writes) != 0 {
		t.Fatal("preflight wrote cloud")
	}
	if _, e := c.Execute(ctx, a, p.ID, p.Digest, "wrong-name", true); e == nil {
		t.Fatal("wrong confirmation accepted")
	}
	if _, e := c.Execute(ctx, a, p.ID, p.Digest, p.Worker, false); e == nil {
		t.Fatal("missing consent accepted")
	}
	if _, e := execute(t, c, artifact(2), p); e == nil {
		t.Fatal("changed source accepted")
	}
	s, e := execute(t, c, a, p)
	verified(t, s, e)
	first := s.ActiveVersion
	endpoint, e := c.API.Endpoint(ctx, s.Worker)
	if e != nil || endpoint.Enabled || endpoint.URL != "https://"+s.Worker+".fixture-account.workers.dev" {
		t.Fatalf("unexpected workers.dev endpoint %+v: %v", endpoint, e)
	}
	if f.source != a.Source {
		t.Fatal("wrong first source")
	}
	b := artifact(2)
	p = prepare(t, c, b, "update", "")
	s, e = execute(t, c, b, p)
	verified(t, s, e)
	if f.source != b.Source || s.ActiveVersion == first {
		t.Fatal("wrong update")
	}
	p = prepare(t, c, b, "rollback", first)
	s, e = execute(t, c, b, p)
	verified(t, s, e)
	if s.ActiveVersion != first || len(s.Versions) != 2 || strings.Join(f.writes, ",") != "create,upload,activate,activate" {
		t.Fatalf("wrong rollback %+v %v", s, f.writes)
	}
}

func TestEnableWorkersDevChecksConsentAndActiveVersion(t *testing.T) {
	f := newFake(t)
	c, store := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer store.Close()
	a := artifact(1)
	p := prepare(t, c, a, "create", "")
	s, err := execute(t, c, a, p)
	verified(t, s, err)

	if _, err = c.EnableWorkersDev(ctx, a.ID, s.Worker, s.ActiveDeployment, s.ActiveVersion, false); err == nil {
		t.Fatal("activation accepted without consent")
	}
	if _, err = c.EnableWorkersDev(ctx, a.ID, s.Worker, s.ActiveDeployment, f.id(), true); err == nil {
		t.Fatal("activation accepted a different confirmed version")
	}
	original := f.current
	f.current.ID = f.id()
	if _, err = c.EnableWorkersDev(ctx, a.ID, s.Worker, s.ActiveDeployment, s.ActiveVersion, true); err == nil {
		t.Fatal("activation accepted a changed remote deployment")
	}
	f.current = original
	if f.endpointEnabled || len(f.writes) != 1 {
		t.Fatal("a rejected activation wrote to Cloudflare")
	}
	for i := 0; i < 2; i++ {
		result, err := c.EnableWorkersDev(ctx, a.ID, s.Worker, s.ActiveDeployment, s.ActiveVersion, true)
		if err != nil || result.Endpoint == nil || !result.Endpoint.Enabled || result.ActiveVersion != s.ActiveVersion {
			t.Fatalf("unexpected public route state %+v: %v", result.Endpoint, err)
		}
	}
	if len(f.writes) != 2 || f.writes[1] != "enable_workers_dev" {
		t.Fatalf("unexpected write sequence %v", f.writes)
	}
}

func TestCreateRejectionRetainsSafeCloudDiagnostic(t *testing.T) {
	f := newFake(t)
	f.fail = "reject_create"
	c, store := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer store.Close()
	a := artifact(1)
	p := prepare(t, c, a, "create", "")
	if _, e := execute(t, c, a, p); e == nil {
		t.Fatal("failed deployment appeared successful")
	}
	s, e := store.Load(ctx, account, a.ID)
	if e != nil || s.Task == nil || s.Task.Status != "recovery_required" ||
		!s.Task.CreateRejected || s.Task.Diagnostic != "Cloudflare 拒绝请求（HTTP 403，错误代码 10000）" || len(f.writes) != 0 {
		t.Fatalf("unexpected rejection state %+v: %v", s.Task, e)
	}
	s, e = c.Reconcile(ctx, a.ID)
	if e != nil || s.Task == nil || s.Task.Status != "cancelled" || s.Task.Pending != "" || s.Worker != "" || len(f.writes) != 0 {
		t.Fatalf("read-only reconciliation did not resolve the rejected creation %+v: %v", s.Task, e)
	}
	newPlan := prepare(t, c, a, "create", "")
	if newPlan.Worker == p.Worker || len(f.writes) != 0 {
		t.Fatal("a new plan reused the rejected target or wrote to Cloudflare")
	}
}
func TestUncertainWritesRecoveredWithoutReplay(t *testing.T) {
	for _, mode := range []string{"create", "upload", "activate"} {
		t.Run(mode, func(t *testing.T) {
			f := newFake(t)
			path := filepath.Join(t.TempDir(), "release.sqlite")
			c, store := open(t, path, f)
			a := artifact(1)
			if mode != "create" {
				s, e := execute(t, c, a, prepare(t, c, a, "create", ""))
				verified(t, s, e)
			}
			f.fail = mode
			op := "update"
			if mode == "create" {
				op = "create"
			}
			b := artifact(2)
			p := prepare(t, c, b, op, "")
			s, e := execute(t, c, b, p)
			if e == nil || s.Task.Status != "recovery_required" {
				t.Fatalf("uncertain write not blocked %+v %v", s, e)
			}
			count := len(f.writes)
			store.Close()
			c, store = open(t, path, f)
			defer store.Close()
			if _, e = c.Prepare(ctx, b, op, ""); e == nil {
				t.Fatal("new plan accepted while uncertain")
			}
			s, e = c.Reconcile(ctx, draftID)
			if e != nil {
				t.Fatal(e)
			}
			want := "verified"
			if mode == "upload" {
				want = "cancelled"
			}
			if s.Task.Status != want || len(f.writes) != count {
				t.Fatalf("unexpected reconciliation %+v writes %v", s, f.writes)
			}
		})
	}
}
func TestRemoteBaselineAndScopeIsolation(t *testing.T) {
	f := newFake(t)
	c, s := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s.Close()
	a := artifact(1)
	st, e := execute(t, c, a, prepare(t, c, a, "create", ""))
	verified(t, st, e)
	p := prepare(t, c, artifact(2), "update", "")
	f.current.ID = f.id()
	if _, e = execute(t, c, artifact(2), p); e == nil || len(f.writes) != 1 {
		t.Fatal("changed remote baseline allowed")
	}
	other, e := s.Load(ctx, strings.Repeat("c", 32), draftID)
	if e != nil || other.Worker != "" || len(other.Versions) != 0 {
		t.Fatal("account leaked")
	}
	if _, e = c.Prepare(ctx, a, "rollback", "not-owned"); e == nil {
		t.Fatal("unowned rollback allowed")
	}
}
