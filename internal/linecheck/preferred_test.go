package linecheck

import (
	"context"
	"net/netip"
	"reflect"
	"sync"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestPreferredIPsUseCurrentBaselineAndDeduplicate(t *testing.T) {
	listed, err := PreferredIPs(context.Background(), "104.25.72.20",
		[]string{"127.0.0.1", "172.66.47.46", "::ffff:104.25.72.20", "172.66.47.46"}, "")
	if err != nil || !reflect.DeepEqual(listed, []netip.Addr{netip.MustParseAddr("104.25.72.20"), netip.MustParseAddr("172.66.47.46")}) {
		t.Fatalf("unexpected candidates: %v, %v", listed, err)
	}
	if _, err := PreferredIPs(context.Background(), "104.25.72.20", nil, "10.0.0.1"); err == nil {
		t.Fatal("accepted manual private address")
	}
}

func TestPreferredIPRankingUsesMedianAndKeepsConnectionSettings(t *testing.T) {
	node := nodeprofile.WSNode{Server: "104.25.72.20", Protocol: "vless", Port: 8443, SNI: "example.com", Host: "example.com", Path: "/ws", Credential: "test-only"}
	cases := []netip.Addr{netip.MustParseAddr(node.Server), netip.MustParseAddr("172.66.47.46"), netip.MustParseAddr("172.66.44.210")}
	var mu sync.Mutex
	seen := map[string]int{}
	result := measurePreferredIPs(context.Background(), node, cases, func(_ context.Context, trial nodeprofile.WSNode) PinnedResult {
		mu.Lock()
		defer mu.Unlock()
		expected := node
		expected.Server = trial.Server
		if !reflect.DeepEqual(trial, expected) {
			t.Errorf("modified fields other than IP: %#v", trial)
		}
		attempt := seen[trial.Server]
		seen[trial.Server]++
		switch trial.Server {
		case "172.66.47.46":
			return PinnedResult{HTTPStatus: 204, Colo: "SEA", DurationMS: []int64{54, 950, 60}[attempt]}
		case "172.66.44.210":
			return PinnedResult{HTTPStatus: 204, Colo: []string{"SEA", "SEA", "LAX"}[attempt], DurationMS: 40}
		default:
			if attempt == 0 {
				return PinnedResult{Stage: "tcp", DurationMS: 3}
			}
			return PinnedResult{HTTPStatus: 204, Colo: "LAX", DurationMS: 50}
		}
	})
	if len(result) != 3 || result[0].IP != "172.66.47.46" || !result[0].Stable || result[0].MedianMS != 60 ||
		result[1].Stable || result[1].Colo != "" || result[2].Successes != 2 {
		t.Fatalf("unexpected ranking: %#v", result)
	}
}
