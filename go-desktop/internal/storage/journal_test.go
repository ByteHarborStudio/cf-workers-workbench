package storage

import (
	"path/filepath"
	"testing"
)

func TestJournalPersistenceAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.sqlite")
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Record("account-a", "worker-a", "preflight", "blocked"); e != nil {
		t.Fatal(e)
	}
	if e = j.Record("account-b", "worker-b", "preflight", "blocked"); e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	j, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	a, e := j.List("account-a")
	if e != nil || len(a) != 1 || a[0].Project != "worker-a" {
		t.Fatalf("account a %#v %v", a, e)
	}
	b, e := j.List("account-b")
	if e != nil || len(b) != 1 || b[0].Project != "worker-b" {
		t.Fatalf("account b %#v %v", b, e)
	}
}
