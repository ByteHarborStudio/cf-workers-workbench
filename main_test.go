package main

import (
	"context"
	"github.com/webhuage-debug/cf-workers-workbench/internal/draft"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
	"strings"
	"testing"
)

func TestBindingOperationGate(t *testing.T) {
	db, e := draft.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &App{drafts: db, service: workbench.NewService(context.Background(), nil, nil)}
	d, e := a.SaveDraft(draft.Draft{Name: "gate-test", Source: "export default { fetch(){return new Response('original')} };", CompatibilityDate: "2026-12-01"})
	if e != nil {
		t.Fatal(e)
	}
	release, e := a.begin()
	if e != nil {
		t.Fatal(e)
	}
	blocked := func(e error) {
		t.Helper()
		if e == nil || !strings.Contains(e.Error(), "另一项工作") {
			t.Fatalf("expected busy error: %v", e)
		}
	}
	changed := d
	changed.Source = "changed"
	_, e = a.SaveDraft(changed)
	blocked(e)
	_, e = a.Connect("test")
	blocked(e)
	e = a.Disconnect()
	blocked(e)
	_, e = a.SelectAccount(strings.Repeat("a", 32))
	blocked(e)
	_, e = a.PreparePublish(d.ID, d.Revision, "create", "")
	blocked(e)
	_, e = a.ExecutePublish(d.ID, d.Revision, "id", "digest", "name", true)
	blocked(e)
	_, e = a.ReconcilePublish(d.ID)
	blocked(e)
	_, e = a.PreviewDraft(d.ID, d.Revision, "", true)
	blocked(e)
	_, e = a.PlanDraft(d.ID, d.Revision)
	blocked(e)
	_, e = a.LocalCheck("")
	blocked(e)
	_, e = a.CloudConnection()
	blocked(e)
	_, e = a.ImportWorker()
	blocked(e)
	_, e = a.ChooseWorkerd()
	blocked(e)
	_, e = a.ProbeWorkersDev(d.ID)
	blocked(e)
	release()
	loaded, e := a.GetDraft(d.ID)
	if e != nil || loaded != d {
		t.Fatal("blocked edit changed saved draft", e)
	}
	changed.Source = "export default { fetch(){return new Response('updated')} };"
	updated, e := a.SaveDraft(changed)
	if e != nil || updated.Revision != d.Revision+1 {
		t.Fatal("gate not released", e)
	}
	if _, e = a.ListPublishEvents(); e == nil {
		t.Fatal("unauthorized release log read")
	}
}
