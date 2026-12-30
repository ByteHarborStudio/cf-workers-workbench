package linecheck

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRankRegionsKeepsAlternativesForOneWorker(t *testing.T) {
	west := RegionalRoute{IP: "104.16.1.1", Colo: "LAX", Protocol: "vless", Latency: 145}
	asia := RegionalRoute{IP: "104.16.1.2", Colo: "NRT", Protocol: "vless", Latency: 210}
	slow := RegionalRoute{IP: "104.16.1.3", Colo: "LAX", Protocol: "vless", Latency: 300}
	trojan := RegionalRoute{IP: "104.16.1.3", Colo: "LAX", Protocol: "trojan", Latency: 180}
	otherNetwork := RegionalRoute{IP: "104.24.2.1", Colo: "LAX", Protocol: "vless", Latency: 350}
	sameNetwork := RegionalRoute{IP: "104.16.1.4", Colo: "LAX", Protocol: "vless", Latency: 320}
	routes := []RegionalRoute{asia, slow, west, trojan, otherNetwork, sameNetwork, west}
	slow.Backup = true
	otherNetwork.Backup = true
	if got := rankRegions(routes); !reflect.DeepEqual(got, []RegionalRoute{trojan, west, otherNetwork, slow, asia}) {
		t.Fatalf("unexpected regional ranking: %+v", got)
	}
}

func TestRegionalScreenPreservesOnlyReachableNetworksForRelay(t *testing.T) {
	fast := netip.MustParseAddr("104.16.1.1")
	sameNetwork := netip.MustParseAddr("104.16.1.2")
	otherNetwork := netip.MustParseAddr("104.16.2.1")
	unreachable := netip.MustParseAddr("104.16.3.1")
	targets := []regionalTarget{{host: "target.example", ips: []netip.Addr{unreachable, otherNetwork, sameNetwork, fast}}}
	screenRegionalTargets(context.Background(), targets, func(_ context.Context, _ string, ip netip.Addr) (time.Duration, string) {
		switch ip {
		case fast:
			return 5 * time.Millisecond, ""
		case sameNetwork:
			return 10 * time.Millisecond, ""
		case otherNetwork:
			return 20 * time.Millisecond, ""
		default:
			return 0, "tls"
		}
	})
	if got := targets[0].ips; !reflect.DeepEqual(got, []netip.Addr{fast, otherNetwork, sameNetwork}) {
		t.Fatalf("wrong TLS shortlist: %v", got)
	}
	report := measureRegionalCandidates(context.Background(), targets, func(_ context.Context, _ string, ip netip.Addr, _ string, _ uuid.UUID) relayResult {
		if ip == unreachable {
			t.Error("a rejected IP reached the relay phase")
		}
		return relayResult{stage: "websocket", httpStatus: 522}
	})
	info := report.Sources[0]
	if report.Tested != 4 || info.RelayIPs != 3 || info.Passed != 0 || len(report.Routes) != 0 ||
		!reflect.DeepEqual(info.Failures, []RegionalFailure{{Stage: "tls", Count: 1}, {Stage: "websocket", HTTPStatus: 522, Count: 6}}) {
		t.Fatalf("unexpected stage totals: %+v", report)
	}
}

func TestRegionalPoolKeepsWorkingSourcesAndIndependentBackup(t *testing.T) {
	targets := []regionalTarget{
		{source: RegionalSource{ID: "offline"}, host: "offline.example", ips: []netip.Addr{netip.MustParseAddr("104.16.5.1")}},
		{source: RegionalSource{ID: "primary"}, host: "primary.example", ips: []netip.Addr{
			netip.MustParseAddr("104.16.0.1"), netip.MustParseAddr("104.16.1.1"),
		}},
		{source: RegionalSource{ID: "backup"}, host: "backup.example", ips: []netip.Addr{netip.MustParseAddr("104.24.0.1")}},
	}
	probe := func(_ context.Context, host string, ip netip.Addr, protocol string, _ uuid.UUID) relayResult {
		if host == "offline.example" {
			return relayResult{stage: "websocket", httpStatus: 522}
		}
		if protocol != "vless" {
			return relayResult{stage: "relay"}
		}
		colo, latency := "LAX", int64(120)
		switch ip.String() {
		case "104.16.1.1":
			colo = "HKG"
		case "104.24.0.1":
			latency = 160
		}
		return relayResult{route: RegionalRoute{IP: ip.String(), Colo: colo, Protocol: protocol, Latency: latency}}
	}
	report := measureRegionalCandidates(context.Background(), targets, probe)
	report.Routes = rankRegions(report.Routes)
	if report.Tested != 4 || len(report.Routes) != 3 || len(report.Sources) != 3 {
		t.Fatalf("unexpected pool report: %+v", report)
	}
	if failure := report.Sources[0].Failures; !reflect.DeepEqual(failure, []RegionalFailure{{Stage: "websocket", HTTPStatus: 522, Count: 2}}) {
		t.Fatalf("missing the offline source's WebSocket reason: %+v", failure)
	}
	if report.Routes[0].Colo != "HKG" || report.Routes[1].Source != "primary" || report.Routes[1].Backup ||
		report.Routes[2].Source != "backup" || !report.Routes[2].Backup {
		t.Fatalf("did not select two regions and an independent backup: %+v", report.Routes)
	}
}

func TestRegionalRetryRejectsColoChangeAndKeepsSpread(t *testing.T) {
	target := regionalTarget{source: RegionalSource{ID: "parent"}, host: "test.example"}
	job := regionalJob{ip: netip.MustParseAddr("104.16.5.1"), protocol: "vless"}
	trial := func(secondColo string) relayResult {
		attempts := 0
		return repeatRegionalProbe(context.Background(), target, job,
			func(_ context.Context, _ string, _ netip.Addr, _ string, _ uuid.UUID) relayResult {
				attempts++
				if attempts == 1 {
					return relayResult{route: RegionalRoute{Colo: "LAX", Latency: 120}}
				}
				return relayResult{route: RegionalRoute{Colo: secondColo, Latency: 150}}
			})
	}
	if got := trial("HKG"); got.stage != "colo_changed" {
		t.Fatalf("inconsistent region was accepted: %+v", got)
	}
	if got := trial("LAX"); got.stage != "" || got.route.Latency != 150 || got.route.Spread != 30 {
		t.Fatalf("missing the slower result or latency spread: %+v", got)
	}
}

func TestRelayRequiresAuthenticatedHTTPSResponse(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	key := uuid.MustParse("00112233-4455-4677-8899-aabbccddeeff")
	for _, protocol := range []string{"vless", "trojan"} {
		for _, status := range []int{204, 404} {
			t.Run(fmt.Sprintf("%s-%d", protocol, status), func(t *testing.T) {
				client, server := net.Pipe()
				defer client.Close()
				deadline := time.Now().Add(2 * time.Second)
				_ = server.SetDeadline(deadline)
				_ = client.SetDeadline(deadline)
				ctx, cancel := context.WithDeadline(context.Background(), deadline)
				defer cancel()
				done := make(chan error, 1)
				go func() {
					defer server.Close()
					want := relayHeader(protocol, key.String())
					got := make([]byte, len(want))
					if _, err := io.ReadFull(server, got); err != nil || !bytes.Equal(got, want) {
						done <- fmt.Errorf("protocol authentication header did not match: %v", err)
						return
					}
					if protocol == "vless" {
						if _, err := server.Write([]byte{0, 0}); err != nil {
							done <- err
							return
						}
					}
					inner := tls.Server(server, fixture.TLS)
					request, err := http.ReadRequest(bufio.NewReader(inner))
					if err != nil {
						done <- err
						return
					}
					if request.Host != relayTestHost || request.URL.Path != "/generate_204" {
						done <- fmt.Errorf("unexpected HTTPS health request: %s %s", request.Host, request.URL.Path)
						return
					}
					_, err = fmt.Fprintf(inner, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\n\r\n", status, http.StatusText(status))
					done <- err
				}()
				got := verifyNodeRelay(ctx, client, protocol, key.String(), &tls.Config{RootCAs: roots, ServerName: "example.com"})
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if got != (status == 204) {
					t.Fatalf("verifyRelay = %v, want %v", got, status == 204)
				}
			})
		}
	}
}
