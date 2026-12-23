package draft

import (
	"context"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
	"path/filepath"
	"strings"
	"testing"
)

const validSource = "export default { fetch() { return new Response('Hello'); } };"

func TestPersistenceAndStaleRevision(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "drafts.sqlite")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Save(ctx, "", 0, "hello-worker", validSource, "2026-12-01")
	if e != nil {
		t.Fatal(e)
	}
	if len(a.SHA256) != 64 || a.Revision != 1 {
		t.Fatal(a)
	}
	b, e := s.Save(ctx, a.ID, a.Revision, a.Name, validSource+"\n", "2026-12-01")
	if e != nil {
		t.Fatal(e)
	}
	if b.Revision != 2 || b.SHA256 == a.SHA256 {
		t.Fatal(b)
	}
	if _, e = s.Save(ctx, a.ID, 1, a.Name, validSource, "2026-12-01"); e == nil {
		t.Fatal("stale revision overwritten")
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	loaded, e := s.Get(ctx, a.ID)
	if e != nil || loaded != b {
		t.Fatalf("reload %+v %v", loaded, e)
	}
	list, e := s.List(ctx)
	if e != nil || len(list) != 1 || list[0].Revision != 2 {
		t.Fatalf("list %+v %v", list, e)
	}
}
func TestValidation(t *testing.T) {
	for _, x := range []struct{ name, source, date string }{{"../bad", validSource, "2026-12-01"}, {"hello", "", "2026-12-01"}, {"hello", strings.Repeat("a", MaxSource+1), "2026-12-01"}, {"hello", "\x00", "2026-12-01"}, {"hello", validSource, "2999-01-01"}, {"hello", validSource, "2026-02-30"}} {
		if Validate(x.name, x.source, x.date) == nil {
			t.Fatalf("invalid input accepted: %s %s", x.name, x.date)
		}
	}
}
func TestPlanTargetsAndBlocksWrites(t *testing.T) {
	s, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	d, e := s.Save(context.Background(), "", 0, "hello-worker", validSource, "2026-12-01")
	if e != nil {
		t.Fatal(e)
	}
	p := workbench.Preflight{Account: "test-account", Name: d.Name, ListingComplete: true}
	a, e := BuildPlan(d, p)
	if e != nil || a.CanExecute || a.Operation != "create" || len(a.Digest) != 64 {
		t.Fatalf("%+v %v", a, e)
	}
	p.ListingComplete = false
	b, e := BuildPlan(d, p)
	if e != nil || b.Operation != "unknown" || b.CanExecute {
		t.Fatalf("%+v %v", b, e)
	}
	p.Exists = true
	c, e := BuildPlan(d, p)
	if e != nil || c.Operation != "update" || c.CanExecute || len(c.Blockers) < 2 {
		t.Fatalf("%+v %v", c, e)
	}
	p.Name = "wrong"
	if _, e = BuildPlan(d, p); e == nil {
		t.Fatal("mismatched target accepted")
	}
	d.Source += "changed"
	p.Name = d.Name
	if _, e = BuildPlan(d, p); e == nil {
		t.Fatal("source hash mismatch accepted")
	}
}
