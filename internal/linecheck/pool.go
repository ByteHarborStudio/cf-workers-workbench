package linecheck

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const MaxRegionalSources = 3

type RegionalSource struct {
	ID          string
	Endpoint    string
	Key         uuid.UUID
	NativeProbe bool
}

type RegionalSourceReport struct {
	ID          string            `json:"id"`
	Host        string            `json:"host"`
	Checked     int               `json:"checked"`
	RelayIPs    int               `json:"relay_ips"`
	Passed      int               `json:"passed"`
	Unavailable string            `json:"unavailable,omitempty"`
	Failures    []RegionalFailure `json:"failures"`
	NativeProbe bool              `json:"native_probe"`
}

type RegionalFailure struct {
	Stage      string `json:"stage"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Count      int    `json:"count"`
}

type regionalTarget struct {
	source         RegionalSource
	host           string
	ips            []netip.Addr
	candidateCount int
	screenFailures map[RegionalFailure]int
}

type regionalJob struct {
	index    int
	ip       netip.Addr
	protocol string
}

type regionalProbe func(context.Context, string, netip.Addr, string, uuid.UUID) relayResult

func CheckRegionalPool(ctx context.Context, sources []RegionalSource, input string) (RegionalReport, error) {
	if len(sources) == 0 || len(sources) > MaxRegionalSources {
		return RegionalReport{}, errors.New("请选择 1 至 3 个已部署的 Worker")
	}
	targets := make([]regionalTarget, len(sources))
	hosts := make(map[string]bool, len(sources))
	for i, source := range sources {
		host, err := regionalHost(source.Endpoint)
		if err != nil {
			return RegionalReport{}, err
		}
		if hosts[host] {
			return RegionalReport{}, errors.New("批量检测入口重复")
		}
		hosts[host] = true
		targets[i] = regionalTarget{source: source, host: host}
	}
	sourceLimited, err := prepareRegionalIPs(ctx, targets, input)
	if err != nil {
		return RegionalReport{}, err
	}
	screenCtx, finishScreen := context.WithTimeout(ctx, 18*time.Second)
	screenRegionalTargets(screenCtx, targets, screenRegionalIP)
	finishScreen()
	testCtx, stop := context.WithTimeout(ctx, 50*time.Second)
	report := measureRegionalCandidates(testCtx, targets, probeRegionalRelay)
	stop()
	benchmarkNativeRoutes(ctx, &report, targets)
	report.Routes = rankRegions(report.Routes)
	report.SourceLimited = sourceLimited
	return report, ctx.Err()
}

func prepareRegionalIPs(ctx context.Context, targets []regionalTarget, input string) (bool, error) {
	if len(input) > 4096 {
		return false, errors.New("候选 IP 列表过长")
	}
	items := strings.FieldsFunc(input, func(r rune) bool {
		return strings.ContainsRune(" \t\r\n,，;；", r)
	})
	if len(items) > regionalMaxIPs {
		return false, errors.New("每次最多添加 64 个候选 IP")
	}
	prefixes, prefixErr := cloudflarePrefixes(ctx)
	if prefixErr != nil && len(items) > 0 {
		return false, errors.New("暂时无法核对 Cloudflare 官方网段。清空手填 IP 后可先测域名解析地址")
	}
	manual := make([]netip.Addr, 0, len(items))
	for _, item := range items {
		ip, err := netip.ParseAddr(item)
		if err != nil || !isPublic(ip.Unmap()) || !inPrefixes(ip.Unmap(), prefixes) {
			return false, errors.New("候选列表只接受 Cloudflare 官方网段内的公网 IP")
		}
		manual = append(manual, ip)
	}
	sourceLimited := prefixErr != nil
	for i := range targets {
		lookupCtx, cancel := context.WithTimeout(ctx, dnsTimeout)
		resolved, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", targets[i].host+".")
		cancel()
		sourceLimited = sourceLimited || err != nil
		targets[i].ips = pickRegionalIPs(manual, resolved, prefixes)
	}
	return sourceLimited, nil
}

func regionalHost(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Host != u.Hostname() ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("需要已核对的 Worker HTTPS 入口")
	}
	return u.Hostname(), nil
}

func pickRegionalIPs(manual, resolved []netip.Addr, prefixes []netip.Prefix) []netip.Addr {
	ips := append([]netip.Addr{}, manual...)
	for _, ip := range resolved {
		if len(prefixes) == 0 || inPrefixes(ip.Unmap(), prefixes) {
			ips = append(ips, ip)
		}
	}
	ips = publicAddresses(append(ips, samplePrefixes(prefixes)...))
	return ips[:min(len(ips), regionalMaxIPs)]
}

func measureRegionalCandidates(ctx context.Context, targets []regionalTarget, probe regionalProbe) RegionalReport {
	report := RegionalReport{Routes: []RegionalRoute{}, Sources: make([]RegionalSourceReport, len(targets))}
	totalRelayIPs := 0
	for i, target := range targets {
		checked := max(len(target.ips), target.candidateCount)
		report.Tested += checked
		totalRelayIPs += len(target.ips)
		report.Sources[i] = RegionalSourceReport{ID: target.source.ID, Host: target.host, Checked: checked, RelayIPs: len(target.ips), Failures: []RegionalFailure{}, NativeProbe: target.source.NativeProbe}
	}
	queue := make(chan regionalJob, totalRelayIPs*2)
	// Alternate sources before trying the next IP so failures on one source cannot take every worker.
	for ipIndex := range regionalRelayIPs {
		for _, protocol := range []string{"vless", "trojan"} {
			for i, target := range targets {
				if ipIndex < len(target.ips) {
					queue <- regionalJob{index: i, ip: target.ips[ipIndex], protocol: protocol}
				}
			}
		}
	}
	close(queue)
	type outcome struct {
		index int
		relayResult
	}
	results := make(chan outcome, len(queue))
	var pending sync.WaitGroup
	for range min(8, len(queue)) {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for job := range queue {
				target := targets[job.index]
				result := repeatRegionalProbe(ctx, target, job, probe)
				results <- outcome{index: job.index, relayResult: result}
			}
		}()
	}
	pending.Wait()
	close(results)
	failures := make([]map[RegionalFailure]int, len(targets))
	for i, target := range targets {
		failures[i] = make(map[RegionalFailure]int, len(target.screenFailures))
		for failure, count := range target.screenFailures {
			failures[i][failure] = count
		}
	}
	var routes []RegionalRoute
	for result := range results {
		if result.stage != "" {
			failures[result.index][RegionalFailure{Stage: result.stage, HTTPStatus: result.httpStatus}]++
		} else {
			report.Sources[result.index].Passed++
			routes = append(routes, result.route)
		}
	}
	for i, counts := range failures {
		for failure, count := range counts {
			failure.Count = count
			report.Sources[i].Failures = append(report.Sources[i].Failures, failure)
		}
		sort.Slice(report.Sources[i].Failures, func(a, b int) bool {
			first, second := report.Sources[i].Failures[a], report.Sources[i].Failures[b]
			if first.Stage != second.Stage {
				return first.Stage < second.Stage
			}
			return first.HTTPStatus < second.HTTPStatus
		})
	}
	report.Routes = append(report.Routes, routes...)
	return report
}

func repeatRegionalProbe(ctx context.Context, target regionalTarget, job regionalJob, probe regionalProbe) relayResult {
	if ctx.Err() != nil {
		return relayResult{stage: "budget"}
	}
	first := probe(ctx, target.host, job.ip, job.protocol, target.source.Key)
	if first.stage != "" {
		return first
	}
	second := probe(ctx, target.host, job.ip, job.protocol, target.source.Key)
	if second.stage != "" {
		return second
	}
	if first.route.Colo == "" || first.route.Colo != second.route.Colo {
		return relayResult{stage: "colo_changed"}
	}
	first.route.Source = target.source.ID
	high, low := max(first.route.Latency, second.route.Latency), min(first.route.Latency, second.route.Latency)
	first.route.Latency = high
	first.route.Spread = high - low
	return first
}
