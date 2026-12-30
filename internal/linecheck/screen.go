package linecheck

import (
	"context"
	"net/netip"
	"sort"
	"sync"
	"time"
)

type regionalScreen func(context.Context, string, netip.Addr) (time.Duration, string)

type screenedIP struct {
	ip      netip.Addr
	latency time.Duration
	stage   string
}

func screenRegionalIP(ctx context.Context, host string, ip netip.Addr) (time.Duration, string) {
	if ctx.Err() != nil {
		return 0, "budget"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	started := time.Now()
	conn, stage, err := dialPinnedTLS(ctx, "tcp", ip, 443, host)
	if err != nil {
		return 0, stage
	}
	_ = conn.Close()
	return time.Since(started), ""
}

func screenRegionalTargets(ctx context.Context, targets []regionalTarget, probe regionalScreen) {
	type job struct{ target, candidate int }
	results := make([][]screenedIP, len(targets))
	jobs := make(chan job, len(targets)*regionalMaxIPs)
	for i, target := range targets {
		results[i] = make([]screenedIP, len(target.ips))
	}
	for i := range regionalMaxIPs {
		for current, target := range targets {
			if i < len(target.ips) {
				jobs <- job{current, i}
			}
		}
	}
	close(jobs)
	var pending sync.WaitGroup
	for range min(12, len(jobs)) {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for next := range jobs {
				target := targets[next.target]
				ip := target.ips[next.candidate]
				latency, stage := probe(ctx, target.host, ip)
				results[next.target][next.candidate] = screenedIP{ip, latency, stage}
			}
		}()
	}
	pending.Wait()

	for i, result := range results {
		targets[i].candidateCount = len(result)
		targets[i].screenFailures = make(map[RegionalFailure]int)
		passed := make([]screenedIP, 0, len(result))
		for _, candidate := range result {
			if candidate.stage != "" {
				targets[i].screenFailures[RegionalFailure{Stage: candidate.stage}]++
				continue
			}
			passed = append(passed, candidate)
		}
		targets[i].ips = selectRelayCandidates(passed)
	}
}

func selectRelayCandidates(passed []screenedIP) []netip.Addr {
	sort.SliceStable(passed, func(i, j int) bool { return passed[i].latency < passed[j].latency })
	preferred := make([]netip.Addr, 0, min(regionalRelayIPs, len(passed)))
	var remaining []netip.Addr
	networks := make(map[netip.Prefix]bool)
	for _, candidate := range passed {
		bits := 48
		if candidate.ip.Is4() {
			bits = 24
		}
		network := netip.PrefixFrom(candidate.ip, bits).Masked()
		if networks[network] {
			remaining = append(remaining, candidate.ip)
			continue
		}
		preferred = append(preferred, candidate.ip)
		networks[network] = true
		if len(preferred) == regionalRelayIPs {
			return preferred
		}
	}
	remaining = remaining[:min(len(remaining), regionalRelayIPs-len(preferred))]
	return append(preferred, remaining...)
}
