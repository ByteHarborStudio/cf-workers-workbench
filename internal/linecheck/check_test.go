package linecheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestProbeRunsRealPinnedTLSAndWebSocket(t *testing.T) {
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.TLS.ServerName != "example.com" || r.Header.Get("Authorization") != "" {
			http.Error(w, "unexpected host, SNI or credentials", http.StatusBadRequest)
			return
		}
		if r.URL.Path == nodeprofile.TrojanPath {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer service.Close()
	address, err := url.Parse(service.URL)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(service.Certificate())
	tlsConfig := &tls.Config{RootCAs: roots, ServerName: "example.com"}
	result := probeHTTPS(context.Background(), "example.com", address.Host, nodeprofile.VLESSPath, tlsConfig)
	if result.TCP == nil || result.TCP.Status != "passed" || result.TLS == nil || result.TLS.Status != "passed" ||
		result.WebSocket == nil || result.WebSocket.Status != "passed" || result.WebSocket.HTTPStatus != http.StatusSwitchingProtocols {
		t.Fatalf("expected a validated WebSocket upgrade, got %+v", result)
	}
	rejected := probeHTTPS(context.Background(), "example.com", address.Host, nodeprofile.TrojanPath, tlsConfig)
	if rejected.WebSocket == nil || rejected.WebSocket.Status != "http_rejected" || rejected.WebSocket.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("expected HTTP rejection distinct from transport failure, got %+v", rejected)
	}
	invalid := tlsConfig.Clone()
	invalid.ServerName = "wrong.example.net"
	certFailure := probeHTTPS(context.Background(), "wrong.example.net", address.Host, nodeprofile.VLESSPath, invalid)
	if certFailure.TCP == nil || certFailure.TCP.Status != "passed" || certFailure.TLS == nil ||
		certFailure.TLS.Status != "certificate" || certFailure.WebSocket != nil {
		t.Fatalf("an invalid TLS certificate should stop probing, got %+v", certFailure)
	}
}

func TestCheckUsesOnlyResolvedPublicIPsAndRanksCompleteLines(t *testing.T) {
	addresses := []netip.Addr{
		netip.MustParseAddr("104.16.0.1"), netip.MustParseAddr("104.16.0.2"),
		netip.MustParseAddr("104.16.0.3"), netip.MustParseAddr("104.16.0.4"),
		netip.MustParseAddr("::ffff:104.16.0.1"), netip.MustParseAddr("10.0.0.4"),
		netip.MustParseAddr("100.64.0.1"), netip.MustParseAddr("::1"),
		netip.MustParseAddr("fe80::1%eth0"), netip.MustParseAddr("192.0.2.1"),
	}
	const host = "workbench-test-0123456789abcdef01234567.test.workers.dev"
	check := checker{
		lookup: func(_ context.Context, network, name string) ([]netip.Addr, error) {
			if name != host+"." || network != "ip" {
				t.Fatalf("unexpected DNS query: %s %s", network, name)
			}
			return addresses, nil
		},
		probe: func(_ context.Context, gotHost string, ip netip.Addr, path string) Path {
			if gotHost != host || (path != nodeprofile.VLESSPath && path != nodeprofile.TrojanPath) {
				t.Errorf("unexpected probe: %s%s", gotHost, path)
			}
			ok := &Step{Status: "passed"}
			switch ip.String() {
			case "104.16.0.1":
				return Path{TCP: ok, TLS: ok, WebSocket: &Step{Status: "passed", DurationMS: 75}}
			case "104.16.0.2":
				return Path{TCP: ok, TLS: ok, WebSocket: &Step{Status: "passed", DurationMS: 25}}
			case "104.16.0.3":
				if path == nodeprofile.TrojanPath {
					return Path{TCP: ok, TLS: ok, WebSocket: &Step{Status: "passed", DurationMS: 5}}
				}
				return Path{TCP: ok, TLS: &Step{Status: "timeout"}}
			case "104.16.0.4":
				return Path{TCP: &Step{Status: "failed"}}
			default:
				t.Errorf("unexpected address %s", ip)
				return Path{}
			}
		},
	}
	report := check.run(context.Background(), host)
	order := []string{}
	for _, line := range report.Lines {
		order = append(order, line.IP)
	}
	if report.DNS.Status != "passed" || !reflect.DeepEqual(order, []string{"104.16.0.2", "104.16.0.1", "104.16.0.3", "104.16.0.4"}) {
		t.Fatalf("unexpected line ranking: %v", order)
	}
}

func TestDNSFailureAndInvalidEndpointStopWithoutProbing(t *testing.T) {
	check := checker{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, errors.New("resolver failed")
	}}
	report := check.run(context.Background(), "test.workers.dev")
	if report.DNS.Status != "failed" || len(report.Lines) != 0 {
		t.Fatal("DNS failure should return before attempting connections")
	}
	for _, endpoint := range []string{
		"https://localhost", "https://example.com",
		"https://workbench-test-0123456789abcdef01234567.test.workers.dev:443",
		"https://workbench-test-0123456789abcdef01234567.test.workers.dev/not-about-the-worker",
	} {
		if _, err := CheckWorkersDev(context.Background(), endpoint); err == nil {
			t.Fatalf("accepted an out-of-scope endpoint: %s", endpoint)
		}
	}
}
