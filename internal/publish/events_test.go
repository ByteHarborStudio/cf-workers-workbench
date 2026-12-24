package publish

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistedReleaseEventsAccountIsolation(t *testing.T) {
	f := newFake(t)
	path := filepath.Join(t.TempDir(), "release.sqlite")
	c, s := open(t, path, f)
	a := artifact(1)
	st, e := execute(t, c, a, prepare(t, c, a, "create", ""))
	verified(t, st, e)
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	logs, e := s.Events(ctx, account)
	if e != nil || len(logs) < 4 {
		t.Fatalf("missing log history %+v %v", logs, e)
	}
	if logs[0].Event != "active_observed" || logs[0].DraftID != draftID {
		t.Fatalf("unexpected log %+v", logs[0])
	}
	if logs[0].ID <= logs[1].ID {
		t.Fatal("incorrect ordering")
	}
	other, e := s.Events(ctx, strings.Repeat("c", 32))
	if e != nil || other == nil || len(other) != 0 {
		t.Fatal("other account log leaked", e)
	}
	if _, e = s.Events(ctx, "invalid"); e == nil {
		t.Fatal("invalid scope accepted")
	}
}
