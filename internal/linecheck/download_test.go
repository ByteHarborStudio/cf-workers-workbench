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
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestDownloadLimitsAndStreamEnd(t *testing.T) {
	ctx := context.Background()
	limits := downloadLimits{bytes: 16, duration: time.Second, stall: 30 * time.Millisecond, segment: time.Second}
	ignoreDeadline := func(time.Time) error { return nil }
	report := readDownload(ctx, strings.NewReader(strings.Repeat("x", 32)), ignoreDeadline, limits)
	if report.Outcome != "byte_limit" || report.Bytes != 16 || len(report.Samples) != 1 || report.Samples[0].Bytes != 16 {
		t.Fatalf("incorrect byte cap: %+v", report)
	}
	report = readDownload(ctx, strings.NewReader("data"), ignoreDeadline, limits)
	if report.Outcome != "file_end" || report.Bytes != 4 {
		t.Fatalf("normal EOF was not reported: %+v", report)
	}
	partial, err := http.ReadResponse(bufio.NewReader(strings.NewReader("HTTP/1.1 200 OK\r\nContent-Length: 16\r\n\r\ndata")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if report = readDownload(ctx, partial.Body, ignoreDeadline, limits); report.Outcome != "disconnected" || report.Bytes != 4 {
		t.Fatalf("truncated body was reported as a normal EOF: %+v", report)
	}
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if report = readDownload(ctx, client, client.SetReadDeadline, limits); report.Outcome != "stalled" {
		t.Fatalf("missing data was not reported as a stall: %+v", report)
	}
	limits.duration = 15 * time.Millisecond
	if report = readDownload(ctx, client, client.SetReadDeadline, limits); report.Outcome != "time_limit" {
		t.Fatalf("overall timeout was reported as an interruption: %+v", report)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if report = readDownload(canceled, strings.NewReader("data"), ignoreDeadline, limits); report.Outcome != "canceled" || report.Bytes != 0 {
		t.Fatalf("cancellation did not stop body reads: %+v", report)
	}
}

func TestDownloadSegmentsIncludeEmptyAndPartialWindows(t *testing.T) {
	samples := finishDownload("file_end", 230, 11500*time.Millisecond, 5*time.Second, []int64{200, 0, 30}).Samples
	if len(samples) != 3 || samples[0].DurationMS != 5000 || samples[1].Bytes != 0 || samples[2].StartMS != 10000 || samples[2].DurationMS != 1500 || samples[2].Bytes != 30 {
		t.Fatalf("incorrect segment accounting: %+v", samples)
	}
}

func TestDownloadUsesPinnedTLSRelayAndKeepsRedirectsAsResults(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	trusted := x509.NewCertPool()
	trusted.AddCert(fixture.Certificate())
	endpoint := netip.MustParseAddr("8.8.8.8")
	source, err := url.Parse(fixture.URL + "/fixture.bin?key=sample")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		protocol, response, outcome string
		status                      int
		bytes                       int64
	}{
		{"vless", "206 Partial Content\r\nContent-Length: 4\r\nContent-Type: application/octet-stream\r\n\r\ndata", "file_end", 206, 4},
		{"trojan", "302 Found\r\nLocation: https://unused.example/file\r\nContent-Length: 0\r\n\r\n", "source_http", 302, 0},
	} {
		t.Run(scenario.protocol, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			deadline := time.Now().Add(3 * time.Second)
			_ = client.SetDeadline(deadline)
			_ = server.SetDeadline(deadline)
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			node := nodeprofile.WSNode{Protocol: scenario.protocol, Credential: "47da6a4e-cc09-495d-9292-3ad1adad2a24"}
			done := make(chan error, 1)
			go func() {
				defer server.Close()
				size, ipOffset := 26, 22
				if scenario.protocol == "trojan" {
					size, ipOffset = 68, 60
				}
				header := make([]byte, size)
				if _, err := io.ReadFull(server, header); err != nil {
					done <- err
					return
				}
				if !bytes.Equal(header[ipOffset:ipOffset+4], endpoint.AsSlice()) {
					done <- fmt.Errorf("relay did not receive the pinned download address")
					return
				}
				if scenario.protocol == "vless" {
					if _, err := server.Write([]byte{0, 0}); err != nil {
						done <- err
						return
					}
				}
				upstream := tls.Server(server, fixture.TLS)
				request, err := http.ReadRequest(bufio.NewReader(upstream))
				if err != nil {
					done <- err
					return
				}
				if request.Host != source.Host || request.URL.RequestURI() != source.RequestURI() || request.Header.Get("Range") != "bytes=0-134217727" {
					done <- fmt.Errorf("tunneled HTTP request did not preserve the source and byte limit")
					return
				}
				_, err = io.WriteString(upstream, "HTTP/1.1 "+scenario.response)
				done <- err
			}()
			report := readRelayDownload(ctx, ctx, client, node, *source, endpoint,
				&tls.Config{ServerName: source.Hostname(), MinVersion: tls.VersionTLS12, RootCAs: trusted})
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if report.Outcome != scenario.outcome || report.HTTPStatus != scenario.status || report.Bytes != scenario.bytes {
				t.Fatalf("unexpected HTTPS relay measurement: %+v", report)
			}
		})
	}
}
