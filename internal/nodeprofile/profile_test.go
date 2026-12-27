package nodeprofile

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestFormatOnlyForMatchingNode(t *testing.T) {
	key, source, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(source, key) || strings.Contains(source, "__NODE_") {
		t.Fatal("generated Worker source contains the credential or unresolved placeholders")
	}
	const endpoint = "https://workbench-test.example.workers.dev"
	link, err := Format("vless", endpoint, key, source, "workers-node")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "vless" || u.User.Username() != key || u.Port() != "443" || u.Query().Get("security") != "tls" || u.Query().Get("type") != "ws" || u.Query().Get("path") != VLESSPath || u.Query().Get("sni") != u.Hostname() {
		t.Fatal("invalid VLESS profile")
	}
	trojan, err := Format("trojan", endpoint, key, source, "workers-node")
	if err != nil {
		t.Fatal(err)
	}
	trojanURL, err := url.Parse(trojan)
	if err != nil || trojanURL.Scheme != "trojan" || trojanURL.User.Username() != key || trojanURL.Query().Get("path") != TrojanPath || trojanURL.Query().Get("security") != "tls" {
		t.Fatal("invalid Trojan profile")
	}
	yaml, err := Format("mihomo", endpoint, key, source, "workers-node")
	if err != nil || !strings.Contains(yaml, "uuid: "+strconv.Quote(key)) || !strings.Contains(yaml, "server: "+strconv.Quote(u.Hostname())) || !strings.Contains(yaml, "path: "+strconv.Quote(VLESSPath)) || !strings.Contains(yaml, "tls: true") || !strings.Contains(yaml, "password: "+strconv.Quote(key)) || !strings.Contains(yaml, "path: "+strconv.Quote(TrojanPath)) {
		t.Fatal("invalid Mihomo profile")
	}
	if _, err := Format("vless", endpoint, key, source+"\n// edited", "workers-node"); err == nil {
		t.Fatal("exported profile for different source")
	}
	if _, err := Format("vless", "https://example.com", key, source, "workers-node"); err == nil {
		t.Fatal("accepted an endpoint outside workers.dev")
	}
	custom, err := FormatForVerifiedDomain("vless", "https://test.example.com", key, source, "workers-node")
	if err != nil {
		t.Fatal(err)
	}
	got, err := url.Parse(custom)
	if err != nil || got.Hostname() != "test.example.com" || got.Query().Get("sni") != got.Hostname() || got.Query().Get("host") != got.Hostname() {
		t.Fatal("custom domain was not used consistently for the endpoint, TLS and WebSocket host")
	}
}

func TestSingBoxProfilesUseVerifiedTLSAndLoopback(t *testing.T) {
	key, source, err := New()
	if err != nil {
		t.Fatal(err)
	}
	const host = "workbench-test.example.workers.dev"
	for _, test := range []struct{ protocol, credential, path string }{
		{"vless", "uuid", VLESSPath},
		{"trojan", "password", TrojanPath},
	} {
		t.Run(test.protocol, func(t *testing.T) {
			config, err := Format("sing-box-"+test.protocol, "https://"+host, key, source, "workers-node")
			if err != nil {
				t.Fatal(err)
			}
			var profile struct {
				Inbounds  []map[string]any
				Outbounds []map[string]any
				Route     map[string]string
			}
			if err := json.Unmarshal([]byte(config), &profile); err != nil {
				t.Fatal(err)
			}
			if len(profile.Inbounds) != 1 || profile.Inbounds[0]["listen"] != "127.0.0.1" || profile.Inbounds[0]["set_system_proxy"] != false {
				t.Fatal("expected a loopback listener with explicit system proxy opt-out")
			}
			if len(profile.Outbounds) != 1 {
				t.Fatal("expected one outbound")
			}
			out := profile.Outbounds[0]
			if out["type"] != test.protocol || out["server"] != host || out["network"] != "tcp" || out[test.credential] != key || out["tag"] != profile.Route["final"] {
				t.Fatal("outbound does not match the requested protocol and route")
			}
			tls, ok := out["tls"].(map[string]any)
			if !ok || tls["enabled"] != true || tls["server_name"] != host || tls["insecure"] == true {
				t.Fatal("expected verified TLS")
			}
			ws, ok := out["transport"].(map[string]any)
			if !ok || ws["type"] != "ws" || ws["path"] != test.path {
				t.Fatal("WebSocket transport does not match the Worker path")
			}
		})
	}
}
