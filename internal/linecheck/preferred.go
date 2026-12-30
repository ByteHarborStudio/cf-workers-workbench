package linecheck

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const preferredIPLimit = 8
const preferredSamples = 3

type PreferredIPResult struct {
	IP        string `json:"ip"`
	Colo      string `json:"colo"`
	Successes int    `json:"successes"`
	Attempts  int    `json:"attempts"`
	MedianMS  int64  `json:"median_ms"`
	Stable    bool   `json:"stable"`
}

// PreferredIPs keeps the current connection address as a baseline. Manual
// additions use the same Cloudflare range check as the regional IP picker.
func PreferredIPs(ctx context.Context, current string, existing []string, input string) ([]netip.Addr, error) {
	if len(input) > 1024 {
		return nil, errors.New("候选 IP 列表过长")
	}
	items := strings.FieldsFunc(input, func(r rune) bool { return strings.ContainsRune(" \t\r\n,，;；", r) })
	if len(items) >= preferredIPLimit {
		return nil, errors.New("最多输入 7 个候选 IP，另测当前连接 IP")
	}
	manual := len(items) != 0
	var addresses []netip.Addr
	for _, item := range items {
		ip, err := netip.ParseAddr(item)
		if err != nil || !isPublic(ip.Unmap()) {
			return nil, errors.New("候选列表只接受公网 IP 地址")
		}
		addresses = append(addresses, ip.Unmap())
	}
	if manual {
		prefixes, err := cloudflarePrefixes(ctx)
		if err != nil {
			return nil, errors.New("暂时无法核对 Cloudflare 网段，可清空手填地址后测试本页 IP")
		}
		for _, ip := range addresses {
			if !inPrefixes(ip, prefixes) {
				return nil, errors.New("手填 IP 需在 Cloudflare 官方网段内")
			}
		}
	} else {
		for _, value := range existing {
			if ip, err := netip.ParseAddr(value); err == nil {
				addresses = append(addresses, ip)
			}
		}
	}
	baseline, err := netip.ParseAddr(current)
	if err != nil || !isPublic(baseline.Unmap()) {
		return nil, errors.New("所选节点的当前地址不是可实测的公网 IP")
	}
	ips := publicAddresses(append([]netip.Addr{baseline}, addresses...))
	if len(ips) < 2 {
		return nil, errors.New("至少需要两个不同的公网 IP 才能对比")
	}
	return ips[:min(len(ips), preferredIPLimit)], nil
}

func MeasurePreferredIPs(ctx context.Context, node nodeprofile.WSNode, ips []netip.Addr) []PreferredIPResult {
	return measurePreferredIPs(ctx, node, ips, VerifyPinnedNode)
}

func measurePreferredIPs(ctx context.Context, node nodeprofile.WSNode, ips []netip.Addr,
	probe func(context.Context, nodeprofile.WSNode) PinnedResult) []PreferredIPResult {
	ips = publicAddresses(ips)
	ips = ips[:min(len(ips), preferredIPLimit)]
	results := make([]PreferredIPResult, len(ips))
	var pending sync.WaitGroup
	slots := make(chan struct{}, 3)
	for index, ip := range ips {
		pending.Add(1)
		go func(index int, address string) {
			defer pending.Done()
			trial := node
			trial.Server = address
			out := PreferredIPResult{IP: address}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				results[index] = out
				return
			}
			var timings []int64
			var colocations = make(map[string]bool)
			for out.Attempts < preferredSamples && ctx.Err() == nil {
				out.Attempts++
				reading := probe(ctx, trial)
				if reading.Stage != "" || reading.HTTPStatus != http.StatusNoContent || reading.Colo == "" {
					continue
				}
				timings = append(timings, reading.DurationMS)
				colocations[reading.Colo] = true
			}
			out.Successes = len(timings)
			if out.Successes > 0 {
				sort.Slice(timings, func(i, j int) bool { return timings[i] < timings[j] })
				out.MedianMS = (timings[(len(timings)-1)/2] + timings[len(timings)/2]) / 2
			}
			if len(colocations) == 1 {
				for out.Colo = range colocations {
				}
			}
			out.Stable = out.Successes == preferredSamples && len(colocations) == 1
			results[index] = out
		}(index, ip.String())
	}
	pending.Wait()
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.Stable != b.Stable {
			return a.Stable
		}
		if a.Successes != b.Successes {
			return a.Successes > b.Successes
		}
		return a.MedianMS < b.MedianMS
	})
	return results
}
