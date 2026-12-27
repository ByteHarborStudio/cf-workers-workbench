package subscription

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const vless = "vless://47da6a4e-cc09-495d-9292-3ad1adad2a24@first.example:443?type=ws#%E7%BA%BF%E8%B7%AF1"
const trojan = "trojan://test-password@second.example:443?security=tls#Second"

func TestSubscriptionUpdatesAtSameAddressAndRestoresPreviousVersion(t *testing.T) {
	var service Service
	t.Cleanup(service.Close)
	input := vless + "\r\n" + trojan + "\n " + vless
	preview, err := service.Inspect(input)
	if err != nil || preview.Count != 2 || !preview.Changed || preview.Duplicates != 1 || len(preview.Added) != 2 {
		t.Fatalf("incorrect initial preview: %+v, %v", preview, err)
	}
	if preview.Added[0].Label != "线路1" || strings.Contains(preview.Added[1].Endpoint, "test-password") {
		t.Fatal("unexpected preview metadata")
	}
	if _, err := service.Publish(vless, preview.Digest); err == nil {
		t.Fatal("accepted input changed after preview")
	}
	first, err := service.Publish(input, preview.Digest)
	if err != nil || first.Version != 1 || first.Count != 2 || !strings.HasPrefix(first.URL, "http://127.0.0.1:") {
		t.Fatalf("initial publish failed: %v", err)
	}
	assertPayload(t, first.URL, vless+"\n"+trojan+"\n")
	if _, err := service.Publish(input, preview.Digest); err == nil {
		t.Fatal("accepted stale preview after publication")
	}
	same, err := service.Inspect(input)
	if err != nil || same.Changed {
		t.Fatalf("identical links should not require a new version: %v", err)
	}
	next, err := service.Inspect(trojan)
	if err != nil || next.Count != 1 || len(next.Removed) != 1 || len(next.Added) != 0 {
		t.Fatalf("incorrect update preview: %+v, %v", next, err)
	}
	second, err := service.Publish(trojan, next.Digest)
	if err != nil || second.URL != first.URL || second.Version != 2 || second.PreviousVersion != 1 {
		t.Fatalf("subscription update failed: %v", err)
	}
	assertPayload(t, first.URL, trojan+"\n")
	restored, err := service.Rollback()
	if err != nil || restored.Version != 1 || restored.URL != first.URL || restored.Count != 2 {
		t.Fatalf("rollback failed: %v", err)
	}
	assertPayload(t, first.URL, vless+"\n"+trojan+"\n")
}

func TestSubscriptionRejectsIncorrectAddressAndMethod(t *testing.T) {
	var service Service
	t.Cleanup(service.Close)
	preview, err := service.Inspect(trojan)
	if err != nil {
		t.Fatal(err)
	}
	state, err := service.Publish(trojan, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 3 * time.Second}
	for _, tc := range []struct {
		method, address, host string
		want                  int
	}{
		{http.MethodGet, state.URL + "0", "", 404},
		{http.MethodGet, state.URL, "external.example", 404},
		{http.MethodPost, state.URL, "", 405},
		{http.MethodHead, state.URL, "", 200},
	} {
		request, err := http.NewRequest(tc.method, tc.address, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.host != "" {
			request.Host = tc.host
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != tc.want {
			t.Fatalf("%s: got HTTP %d, expected %d", tc.method, response.StatusCode, tc.want)
		}
	}
	service.Close()
	if response, err := client.Get(state.URL); err == nil {
		response.Body.Close()
		t.Fatal("subscription endpoint remained online after Close")
	}
	if _, err := service.Publish(trojan, preview.Digest); err == nil {
		t.Fatal("closed subscription reopened")
	}
}

func TestSubscriptionDoesNotEchoInvalidCredentials(t *testing.T) {
	var service Service
	for _, input := range []string{
		vless + "\nhttps://private-entry@example.test:443",
		"vless://private-entry@example.test:443",
		"trojan://private-entry@example.test",
		"trojan://private-entry@example.test:65536",
		"trojan://private-entry@example.test:443?bad=%\rquery",
	} {
		_, err := service.Inspect(input)
		if err == nil || strings.Contains(err.Error(), "private-entry") {
			t.Fatal("invalid input accepted or leaked")
		}
	}
}

func assertPayload(t *testing.T, address, want string) {
	t.Helper()
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected subscription response: %s", response.Status)
	}
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil || string(decoded) != want {
		t.Fatal("decoded response did not match the published nodes")
	}
}
