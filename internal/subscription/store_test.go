package subscription

import (
	"path/filepath"
	"testing"
)

func TestPersistentSubscriptionReloadsAndPreservesPreviousOnFailedWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subscriptions.sqlite")
	open := func() *Service {
		t.Helper()
		service, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(service.Close)
		return service
	}
	first := open()
	if status, err := first.Status(); err != nil || status.Version != 0 || status.URL != "" {
		t.Fatalf("a new store unexpectedly has a version or listener: %v", err)
	}
	publish := func(service *Service, input string) State {
		t.Helper()
		preview, err := service.Inspect(input)
		if err != nil {
			t.Fatal(err)
		}
		state, err := service.Publish(input, preview.Digest)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	publish(first, websocketVLESS)
	second := publish(first, websocketTrojan)
	first.Close()

	reopened := open()
	status, err := reopened.Status()
	if err != nil || status.Version != second.Version || status.PreviousVersion != 1 || status.SingBoxURL == "" {
		t.Fatalf("restart did not reload both versions and the client formats: %v", err)
	}
	assertPayload(t, status.URL, websocketTrojan+"\n")
	if draft, err := reopened.Draft(status.Version); err != nil || draft != websocketTrojan {
		t.Fatalf("saved draft could not be restored: %v", err)
	}
	if _, err := reopened.Draft(1); err == nil {
		t.Fatal("stale version was loaded into the editor")
	}
	if _, err := reopened.db.Exec(`CREATE TRIGGER fail_write BEFORE UPDATE ON subscription
		BEGIN SELECT RAISE(ABORT, 'test write failure'); END`); err != nil {
		t.Fatal(err)
	}
	preview, err := reopened.Inspect(websocketVLESS + "\n" + websocketTrojan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Publish(websocketVLESS+"\n"+websocketTrojan, preview.Digest); err == nil {
		t.Fatal("a failed SQLite update appeared successful")
	}
	assertPayload(t, status.URL, websocketTrojan+"\n")
	if _, err := reopened.Rollback(); err == nil {
		t.Fatal("a failed rollback appeared successful")
	}
	assertPayload(t, status.URL, websocketTrojan+"\n")
	if _, err := reopened.db.Exec("DROP TRIGGER fail_write"); err != nil {
		t.Fatal(err)
	}
	rollback, err := reopened.Rollback()
	if err != nil || rollback.Version != 1 || rollback.PreviousVersion != 2 {
		t.Fatalf("a saved rollback could not be published after reopening: %v", err)
	}
	assertPayload(t, status.URL, websocketVLESS+"\n")
	other := open()
	if next := publish(other, websocketVLESS+"\n"+websocketTrojan); next.Version != 3 || next.PreviousVersion != 1 {
		t.Fatal("a second desktop instance lost the monotonic version counter")
	}
	assertPayload(t, status.URL, websocketVLESS+"\n"+websocketTrojan+"\n")
}
