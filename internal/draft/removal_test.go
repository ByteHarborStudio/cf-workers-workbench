package draft

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRemoveAndRestoreNodeDraft(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "drafts.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	node, err := store.Save(ctx, "", 0, "node", nodeSourcePrefix+validSource, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	generic, err := store.Save(ctx, "", 0, "ordinary", validSource, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveNode(ctx, generic.ID, generic.Revision); err == nil {
		t.Fatal("accepted a normal Worker draft")
	}
	if err := store.RemoveNode(ctx, node.ID, node.Revision+1); err == nil {
		t.Fatal("accepted a stale removal selection")
	}
	if err := store.RemoveNode(ctx, node.ID, node.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, node.ID); err == nil {
		t.Fatal("removed node can still be opened")
	}
	if _, err := store.Save(ctx, node.ID, node.Revision, node.Name, node.Source, node.CompatibilityDate); err == nil {
		t.Fatal("removed node can still be overwritten by an old window")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	active, err := store.List(ctx)
	if err != nil || len(active) != 1 || active[0].ID != generic.ID {
		t.Fatalf("active list includes incorrect drafts: %v, %v", active, err)
	}
	removed, err := store.ListRemovedNodes(ctx)
	if err != nil || len(removed) != 1 || removed[0].ID != node.ID {
		t.Fatalf("removed node should survive a restart: %v, %v", removed, err)
	}
	if err := store.RestoreNode(ctx, node.ID); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Get(ctx, node.ID)
	if err != nil || restored != node {
		t.Fatalf("restore must keep the same identity, revision and source: %v", err)
	}
}
