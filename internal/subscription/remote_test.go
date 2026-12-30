package subscription

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestCloudPublicationReconcilesDroppedConfirmation(t *testing.T) {
	secret := strings.Repeat("a", 64)
	key := strings.Repeat("b", 64)
	status := remoteStatus{Protocol: "cfworkbench-subscription-v1"}
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != remoteAdminPath || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("unexpected remote request")
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			var action remoteAction
			if json.NewDecoder(r.Body).Decode(&action) != nil || action.Expected != status.Revision ||
				action.Operation != "publish" || action.Profiles == nil || action.Profiles.Count != 1 ||
				action.Profiles.Base64 == "" || action.Profiles.Mihomo == "" || action.Profiles.SingBox == "" {
				t.Error("did not receive the published local profiles")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			status.Revision++
			status.RequestID, status.Key, status.Count, status.Profiles = action.RequestID, key, action.Profiles.Count, true
			status.PublishedAt = "2026-12-29T12:00:00Z"
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(status)
	}))
	defer server.Close()
	remote := &Remote{origin: server.URL, secret: secret, client: server.Client()}
	var service Service
	t.Cleanup(service.Close)
	preview, err := service.Inspect(websocketVLESS)
	if err != nil {
		t.Fatal(err)
	}
	local, err := service.Publish(websocketVLESS, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if before, err := remote.Status(ctx); err != nil || before.Revision != 0 || before.URL != "" {
		t.Fatalf("could not read an unpublished service: %v", err)
	}
	state, err := remote.Update(ctx, &service, "publish", 0, local.Version)
	if err != nil || state.Revision != 1 || state.MihomoURL != server.URL+"/subscription/"+key+"/mihomo.yaml" || state.SingBoxURL == "" {
		t.Fatalf("remote did not reconcile the committed version: %v", err)
	}
	if _, err := remote.Update(ctx, &service, "publish", 1, local.Version+1); err == nil {
		t.Fatal("a stale local version reached the cloud")
	}
}

func TestCloudServiceRejectsNonHTTPSAndCredentialsInOrigin(t *testing.T) {
	key := strings.Repeat("a", 64)
	for _, origin := range []string{"http://example.test", "https://name:pass@example.test", "https://example.test/?name=secret", "https://example.test/worker", "https://example.test:80"} {
		if _, err := NewRemote(origin, key); err == nil {
			t.Fatal("an invalid subscription origin was accepted")
		}
	}
	if _, err := NewRemote("https://instance.example.workers.dev/", key); err != nil {
		t.Fatal(err)
	}
}
