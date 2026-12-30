package linecheck

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const DownloadLimit = 128 << 20
const DownloadTime = 30 * time.Second
const downloadStall = 5 * time.Second
const downloadSegment = 5 * time.Second
const downloadSetup = 12 * time.Second

type DownloadSample struct {
	StartMS    int64 `json:"start_ms"`
	DurationMS int64 `json:"duration_ms"`
	Bytes      int64 `json:"bytes"`
}

type DownloadReport struct {
	Outcome               string           `json:"outcome"`
	HTTPStatus            int              `json:"http_status"`
	Bytes                 int64            `json:"bytes"`
	DurationMS            int64            `json:"duration_ms"`
	AverageBytesPerSecond int64            `json:"average_bytes_per_second"`
	Samples               []DownloadSample `json:"samples"`
}

func ParseDownloadURL(raw string) (url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 4096 || parsed.Scheme != "https" || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return url.URL{}, errors.New("请输入公开 HTTPS 文件的直接下载地址")
	}
	if port := parsed.Port(); port != "" {
		if value, err := strconv.ParseUint(port, 10, 16); err != nil || value == 0 {
			return url.URL{}, errors.New("下载地址的端口无效")
		}
	}
	host := parsed.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublic(ip.Unmap()) {
			return url.URL{}, errors.New("下载源需要公网地址")
		}
	} else if !strings.Contains(strings.TrimSuffix(host, "."), ".") {
		return url.URL{}, errors.New("下载源需要完整域名或公网 IP")
	}
	return *parsed, nil
}

// MeasureDownload reads one bounded stream through the exact subscription node.
func MeasureDownload(ctx context.Context, node nodeprofile.WSNode, source url.URL) DownloadReport {
	setup, cancel := context.WithTimeout(ctx, downloadSetup)
	defer cancel()
	endpoint, stage := downloadAddress(setup, source.Hostname())
	if stage != "" {
		return downloadFailure(ctx, "source_"+stage, 0)
	}
	nodeIP, stage := downloadAddress(setup, node.Server)
	if stage != "" {
		return downloadFailure(ctx, "node_"+stage, 0)
	}
	deadline, _ := setup.Deadline()
	outer, response, stage, err := dialPinnedWebSocket(setup, nodeIP, node, node.Path, time.Until(deadline))
	if response != nil && response.Body != nil {
		defer response.Body.Close()
	}
	if err != nil {
		return downloadFailure(ctx, "node_"+stage, 0)
	}
	defer outer.Close()
	stop := context.AfterFunc(ctx, func() { _ = outer.Close() })
	defer stop()
	outer.SetReadLimit(1 << 20)
	stream := &binaryStream{Conn: outer}
	if err := stream.SetDeadline(deadline); err != nil {
		return downloadFailure(ctx, "relay", 0)
	}
	return readRelayDownload(ctx, setup, stream, node, source, endpoint, &tls.Config{ServerName: source.Hostname(), MinVersion: tls.VersionTLS12})
}

func readRelayDownload(ctx, setup context.Context, stream net.Conn, node nodeprofile.WSNode, source url.URL, endpoint netip.Addr, config *tls.Config) DownloadReport {
	port := uint16(443)
	if configured := source.Port(); configured != "" {
		value, _ := strconv.ParseUint(configured, 10, 16)
		port = uint16(value)
	}
	header := relayHeaderTo(node.Protocol, node.Credential, endpoint.String(), port)
	tunnel, err := openRelayTLS(setup, stream, node.Protocol, header, config)
	if err != nil {
		return downloadFailure(ctx, "relay", 0)
	}
	request, err := http.NewRequestWithContext(setup, http.MethodGet, source.String(), nil)
	if err != nil {
		return downloadFailure(ctx, "source_address", 0)
	}
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Range", "bytes=0-"+strconv.Itoa(DownloadLimit-1))
	request.Close = true
	if err := request.Write(tunnel); err != nil {
		return downloadFailure(ctx, "source_response", 0)
	}
	incoming := &io.LimitedReader{R: tunnel, N: 64 << 10}
	reader := bufio.NewReader(incoming)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return downloadFailure(ctx, "source_response", 0)
	}
	// Closing the socket ends the transfer even when the server sends more than the requested range.
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		return downloadFailure(ctx, "source_http", response.StatusCode)
	}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	encoding := response.Header.Get("Content-Encoding")
	if mediaType == "text/html" || response.Body == http.NoBody || (encoding != "" && !strings.EqualFold(encoding, "identity")) {
		return downloadFailure(ctx, "source_type", response.StatusCode)
	}
	incoming.N = DownloadLimit + (8 << 20) // Allow framing overhead in addition to the measured payload.
	report := readDownload(ctx, response.Body, tunnel.SetReadDeadline, downloadLimits{
		bytes: DownloadLimit, duration: DownloadTime, stall: downloadStall, segment: downloadSegment,
	})
	report.HTTPStatus = response.StatusCode
	return report
}

func downloadAddress(ctx context.Context, host string) (netip.Addr, string) {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if !isPublic(ip) {
			return netip.Addr{}, "address"
		}
		return ip, ""
	}
	lookup, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	resolved, err := net.DefaultResolver.LookupNetIP(lookup, "ip", strings.TrimSuffix(host, ".")+".")
	if err != nil {
		return netip.Addr{}, "dns"
	}
	addresses := publicAddresses(resolved)
	for _, ip := range addresses {
		if ip.Is4() {
			return ip, ""
		}
	}
	if len(addresses) == 0 {
		return netip.Addr{}, "address"
	}
	return addresses[0], ""
}

type downloadLimits struct {
	bytes                    int64
	duration, stall, segment time.Duration
}

func readDownload(ctx context.Context, body io.Reader, setDeadline func(time.Time) error, limits downloadLimits) DownloadReport {
	started := time.Now()
	ends := started.Add(limits.duration)
	buckets := make([]int64, (limits.duration-1)/limits.segment+1)
	buffer := make([]byte, 32<<10)
	var total int64
	var outcome string
	for outcome == "" {
		if ctx.Err() != nil {
			outcome = "canceled"
			break
		}
		deadline := ends
		if idle := time.Now().Add(limits.stall); idle.Before(deadline) {
			deadline = idle
		}
		// A TLS response can still have buffered data after its transport closes.
		if err := setDeadline(deadline); err != nil && !errors.Is(err, io.ErrClosedPipe) && !errors.Is(err, net.ErrClosed) {
			outcome = "disconnected"
			break
		}
		n, err := body.Read(buffer[:min(int64(len(buffer)), limits.bytes-total)])
		now := time.Now()
		if n > 0 {
			total += int64(n)
			index := min(int(now.Sub(started)/limits.segment), len(buckets)-1)
			buckets[index] += int64(n)
		}
		var failure net.Error
		switch {
		case ctx.Err() != nil:
			outcome = "canceled"
		case total >= limits.bytes:
			outcome = "byte_limit"
		case !now.Before(ends):
			outcome = "time_limit"
		case errors.Is(err, io.EOF):
			outcome = "file_end"
		case errors.As(err, &failure) && failure.Timeout():
			outcome = "stalled"
		case err != nil || n == 0:
			outcome = "disconnected"
		}
	}
	return finishDownload(outcome, total, min(time.Since(started), limits.duration), limits.segment, buckets)
}

func finishDownload(outcome string, bytes int64, elapsed, interval time.Duration, buckets []int64) DownloadReport {
	if bytes > 0 {
		elapsed = max(elapsed, time.Millisecond)
	}
	report := DownloadReport{Outcome: outcome, Bytes: bytes, DurationMS: elapsed.Milliseconds(), Samples: []DownloadSample{}}
	if bytes > 0 {
		report.AverageBytesPerSecond = int64(float64(bytes) / max(elapsed.Seconds(), 0.001))
	}
	for i, value := range buckets {
		start := time.Duration(i) * interval
		if start >= elapsed {
			break
		}
		duration := min(interval, elapsed-start)
		report.Samples = append(report.Samples, DownloadSample{start.Milliseconds(), max(1, duration.Milliseconds()), value})
	}
	return report
}

func downloadFailure(ctx context.Context, outcome string, status int) DownloadReport {
	if ctx.Err() != nil {
		outcome = "canceled"
	}
	return DownloadReport{Outcome: outcome, HTTPStatus: status, Samples: []DownloadSample{}}
}
