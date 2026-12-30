package linecheck

import (
	"context"
	"net/netip"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestSubscriptionProbeFallsBackToPublicDNSWithoutRequiringCloudflareHeaders(t *testing.T) {
	private := netip.MustParseAddr("127.0.0.1")
	first := netip.MustParseAddr("8.8.8.8")
	second := netip.MustParseAddr("1.1.1.1")
	node := nodeprofile.WSNode{Server: "fixture.example", Host: "fixture.example", SNI: "fixture.example"}
	lookup := func(_ context.Context, family, host string) ([]netip.Addr, error) {
		if family != "ip" || host != "fixture.example." {
			t.Fatalf("unexpected DNS request: %s %s", family, host)
		}
		return []netip.Addr{private, first, second}, nil
	}
	var tried []netip.Addr
	probe := func(_ context.Context, ip netip.Addr, input nodeprofile.WSNode, requireColo bool) PinnedResult {
		if requireColo || input.Host != node.Host || input.SNI != node.SNI || ip == private {
			t.Fatal("the probe altered the node identity or accepted a private address")
		}
		tried = append(tried, ip)
		if len(tried) == 1 {
			return PinnedResult{Stage: "tcp"}
		}
		return PinnedResult{HTTPStatus: 204}
	}
	result := verifySubscriptionNode(context.Background(), node, lookup, probe)
	if result.HTTPStatus != 204 || result.Stage != "" || len(tried) != 2 {
		t.Fatalf("a working DNS fallback was not used: %+v, tried %v", result, tried)
	}
	node.Server = private.String()
	if result := verifySubscriptionNode(context.Background(), node, lookup, probe); result.Stage != "address" || len(tried) != 2 {
		t.Fatal("private IP bypassed DNS filtering")
	}
}
