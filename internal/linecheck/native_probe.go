package linecheck

import (
	"context"
	"crypto/tls"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const nativeProbeBytes = 1 << 20
const nativeWarmupBytes = 128 << 10
const nativeSampleLimit = 6

type nativeSampleKey struct{ source, ip, colo string }

func benchmarkNativeRoutes(ctx context.Context, report *RegionalReport, targets []regionalTarget) {
	byID := make(map[string]regionalTarget)
	for _, target := range targets {
		if target.source.NativeProbe {
			byID[target.source.ID] = target
		}
	}
	if len(byID) == 0 || len(report.Routes) == 0 {
		return
	}
	order := nativeSampleOrder(report.Routes, byID)
	limited := make(map[string]bool)
	rates := make(map[nativeSampleKey]int64, len(order))
	for _, route := range order {
		if limited[route.Source] || ctx.Err() != nil {
			continue
		}
		target := byID[route.Source]
		rate, status := readNativeSample(ctx, target, route)
		if status == http.StatusTooManyRequests {
			limited[route.Source] = true
		}
		if rate == 0 {
			for i := range report.Sources {
				if report.Sources[i].ID == route.Source {
					addNativeFailure(&report.Sources[i], status)
					break
				}
			}
		}
		rates[nativeSampleKey{route.Source, route.IP, route.Colo}] = rate
	}
	for i := range report.Routes {
		route := &report.Routes[i]
		route.Download = rates[nativeSampleKey{route.Source, route.IP, route.Colo}]
	}
}

func addNativeFailure(source *RegionalSourceReport, status int) {
	for i := range source.Failures {
		failure := &source.Failures[i]
		if failure.Stage == "download" && failure.HTTPStatus == status {
			failure.Count++
			return
		}
	}
	source.Failures = append(source.Failures, RegionalFailure{Stage: "download", HTTPStatus: status, Count: 1})
}

func nativeSampleOrder(routes []RegionalRoute, sources map[string]regionalTarget) []RegionalRoute {
	ranked := append([]RegionalRoute(nil), routes...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].Latency != ranked[j].Latency {
			return ranked[i].Latency < ranked[j].Latency
		}
		if ranked[i].Source != ranked[j].Source {
			return ranked[i].Source < ranked[j].Source
		}
		return ranked[i].IP < ranked[j].IP
	})
	var samples []RegionalRoute
	regions := make(map[string]bool)
	selected := make(map[nativeSampleKey]bool)
	for _, preferNewColo := range []bool{true, false} {
		for _, route := range ranked {
			if len(samples) == nativeSampleLimit {
				return samples
			}
			key := nativeSampleKey{route.Source, route.IP, route.Colo}
			if _, hasProbe := sources[route.Source]; !hasProbe || selected[key] || (preferNewColo && regions[route.Colo]) {
				continue
			}
			regions[route.Colo], selected[key] = true, true
			samples = append(samples, route)
		}
	}
	return samples
}

func readNativeSample(ctx context.Context, target regionalTarget, route RegionalRoute) (int64, int) {
	ip, err := netip.ParseAddr(route.IP)
	if err != nil || !isPublic(ip) {
		return 0, 0
	}
	var direct net.Dialer
	address := net.JoinHostPort(ip.String(), "443")
	transport := &http.Transport{
		DisableCompression: true,
		TLSClientConfig:    &tls.Config{ServerName: target.host, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return direct.DialContext(ctx, network, address)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	endpoint := url.URL{Scheme: "https", Host: target.host, Path: nodeprofile.ProbePath}
	return sampleNativeResponse(ctx, client, endpoint, target.source.Key.String(), route.Colo)
}

func sampleNativeResponse(ctx context.Context, client *http.Client, endpoint url.URL, key, expectedColo string) (int64, int) {
	endpoint.RawQuery = "bytes=" + strconv.Itoa(nativeProbeBytes)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return 0, 0
	}
	request.Header.Set(nodeprofile.ProbeAuthHeader, key)
	request.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(request)
	if err != nil {
		return 0, 0
	}
	defer response.Body.Close()
	content, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	encoding := response.Header.Get("Content-Encoding")
	colo := rayColo.FindStringSubmatch(response.Header.Get("CF-Ray"))
	if response.StatusCode != http.StatusOK || response.Header.Get(nodeprofile.ProbeHeader) != nodeprofile.ProbeVersion ||
		content != "application/octet-stream" || (encoding != "" && encoding != "identity") || len(colo) != 2 || colo[1] != expectedColo {
		return 0, response.StatusCode
	}
	if _, err := io.CopyN(io.Discard, response.Body, nativeWarmupBytes); err != nil {
		return 0, response.StatusCode
	}
	started := time.Now()
	bytesRead, err := io.CopyN(io.Discard, response.Body, nativeProbeBytes-nativeWarmupBytes)
	if err != nil {
		return 0, response.StatusCode
	}
	return int64(float64(bytesRead) / max(time.Since(started).Seconds(), 0.000001)), response.StatusCode
}
