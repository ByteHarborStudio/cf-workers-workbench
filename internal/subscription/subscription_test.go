package subscription

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

const vless = "vless://47da6a4e-cc09-495d-9292-3ad1adad2a24@first.example:443?type=ws#%E7%BA%BF%E8%B7%AF1"
const trojan = "trojan://test-password@second.example:443?security=tls#Second"
const websocketVLESS = "vless://47da6a4e-cc09-495d-9292-3ad1adad2a24@first.example:443?type=ws&security=tls&encryption=none&sni=tls.example&host=edge.example&path=%2Fvless#Shared"
const websocketTrojan = "trojan://test-password@second.example:8443?type=ws&security=tls&path=%2Ftrojan#Shared"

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

func TestAllFormatsFollowPublicationAndRollback(t *testing.T) {
	var service Service
	t.Cleanup(service.Close)
	publish := func(input string) State {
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
	first := publish(websocketVLESS + "\n" + websocketTrojan)
	if first.MihomoURL != first.URL+"/mihomo.yaml" || first.SingBoxURL != first.URL+"/sing-box.json" {
		t.Fatal("expected distinct addresses for the translated profiles")
	}
	yaml, profile := checkClientProfiles(t, first)
	for _, client := range []struct{ agent, contentType string }{
		{"v2rayN/7.22", "text/plain"},
		{"Mihomo/1.19", "application/yaml"},
		{"sing-box/1.13", "application/json"},
	} {
		checkAutomaticProfile(t, first.AutoURL, client.agent, http.StatusOK, client.contentType)
	}
	second := publish(websocketVLESS)
	if second.AutoURL != first.AutoURL || second.MihomoURL != first.MihomoURL || second.SingBoxURL != first.SingBoxURL {
		t.Fatal("profile addresses changed during update")
	}
	if updated := fetchProfile(t, first.SingBoxURL, "application/json"); strings.Contains(updated, "second.example") {
		t.Fatal("sing-box still serves a removed node")
	}
	if updated := fetchProfile(t, first.MihomoURL, "application/yaml"); strings.Contains(updated, "second.example") {
		t.Fatal("Mihomo still serves a removed node")
	}
	if _, err := service.Rollback(); err != nil {
		t.Fatal(err)
	}
	if fetchProfile(t, first.SingBoxURL, "application/json") != profile ||
		fetchProfile(t, first.MihomoURL, "application/yaml") != yaml {
		t.Fatal("rollback did not restore the two profiles")
	}

	mixed := websocketVLESS + "\n\n" + trojan
	preview, err := service.Inspect(mixed)
	if err != nil || !reflect.DeepEqual(preview.UnsupportedLines, []int{3}) {
		t.Fatalf("did not identify the unsupported line: %+v, %v", preview, err)
	}
	partial := publish(mixed)
	if partial.MihomoURL != "" || partial.SingBoxURL != "" {
		t.Fatal("partial translations were offered")
	}
	assertPayload(t, partial.URL, websocketVLESS+"\n"+trojan+"\n")
	checkAutomaticProfile(t, partial.AutoURL, "Clash.Meta/1.18", http.StatusNotFound, "")
	checkAutomaticProfile(t, partial.AutoURL, "v2rayN/7.22", http.StatusOK, "text/plain")
	for _, address := range []string{first.MihomoURL, first.SingBoxURL} {
		client := http.Client{Timeout: 3 * time.Second}
		response, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 404 {
			t.Fatal("an unsupported version should not serve an incomplete translation")
		}
	}
	restored, err := service.Rollback()
	if err != nil || restored.MihomoURL != first.MihomoURL || restored.SingBoxURL != first.SingBoxURL {
		t.Fatal("rollback did not re-enable the original client addresses")
	}
}

func checkAutomaticProfile(t *testing.T, address, agent string, status int, mediaType string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", agent)
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != status || response.Header.Get("Vary") != "User-Agent" ||
		!strings.HasPrefix(response.Header.Get("Content-Type"), mediaType) {
		t.Fatalf("%s: unexpected response status or content type", agent)
	}
}

func checkClientProfiles(t *testing.T, state State) (string, string) {
	t.Helper()
	yaml := fetchProfile(t, state.MihomoURL, "application/yaml")
	for _, field := range []string{`servername: "tls.example"`, `Host: "edge.example"`, `path: "/vless"`, `port: 8443`, `name: "Shared (2)"`} {
		if !strings.Contains(yaml, field) {
			t.Fatalf("Mihomo profile is missing %s", field)
		}
	}
	raw := fetchProfile(t, state.SingBoxURL, "application/json")
	var profile struct {
		Outbounds []struct {
			Type, Tag, Server string
			Port              int `json:"server_port"`
			Outbounds         []string
			TLS               struct {
				Enabled    bool
				Insecure   bool
				ServerName string `json:"server_name"`
			}
			Transport struct {
				Path    string
				Headers map[string]string
			}
		}
		Route map[string]string
	}
	if err := json.Unmarshal([]byte(raw), &profile); err != nil {
		t.Fatal(err)
	}
	if len(profile.Outbounds) != 3 {
		t.Fatal("expected two nodes and a selector")
	}
	first, second, selector := profile.Outbounds[0], profile.Outbounds[1], profile.Outbounds[2]
	if first.Type != "vless" || second.Type != "trojan" || second.Port != 8443 ||
		!first.TLS.Enabled || first.TLS.Insecure || first.TLS.ServerName != "tls.example" ||
		first.Transport.Headers["Host"] != "edge.example" || first.Transport.Path != "/vless" ||
		selector.Type != "selector" || selector.Tag != profile.Route["final"] ||
		!reflect.DeepEqual(selector.Outbounds, []string{first.Tag, second.Tag}) {
		t.Fatal("sing-box profile lost node settings or selector membership")
	}
	return yaml, raw
}

func fetchProfile(t *testing.T, address, mediaType string) string {
	t.Helper()
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), mediaType) ||
		response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected profile response: %s", response.Status)
	}
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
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
