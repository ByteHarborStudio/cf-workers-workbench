package linecheck

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

// VerifySubscriptionNode measures the saved route without requiring Cloudflare-specific response headers.
func VerifySubscriptionNode(ctx context.Context, node nodeprofile.WSNode) PinnedResult {
	return verifySubscriptionNode(ctx, node, net.DefaultResolver.LookupNetIP, pinnedResult)
}

func verifySubscriptionNode(ctx context.Context, node nodeprofile.WSNode,
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	probe func(context.Context, netip.Addr, nodeprofile.WSNode, bool) PinnedResult) PinnedResult {
	if ip, err := netip.ParseAddr(node.Server); err == nil {
		ip = ip.Unmap()
		if !isPublic(ip) {
			return PinnedResult{Stage: "address"}
		}
		return probe(ctx, ip, node, false)
	}
	started := time.Now()
	lookupCtx, cancel := context.WithTimeout(ctx, dnsTimeout)
	resolved, err := lookup(lookupCtx, "ip", strings.TrimSuffix(node.Server, ".")+".")
	cancel()
	if err != nil {
		return PinnedResult{Stage: "dns"}
	}
	ips := publicAddresses(resolved)
	if len(ips) == 0 {
		return PinnedResult{Stage: "address"}
	}
	var result PinnedResult
	for _, ip := range ips[:min(len(ips), 2)] {
		trial, cancel := context.WithTimeout(ctx, 3*time.Second)
		result = probe(trial, ip, node, false)
		cancel()
		if result.Stage == "" || ctx.Err() != nil {
			break
		}
	}
	result.DurationMS = time.Since(started).Milliseconds()
	return result
}
