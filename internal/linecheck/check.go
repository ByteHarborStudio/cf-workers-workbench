package linecheck

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const (
	dnsTimeout  = 4 * time.Second
	pathTimeout = 4 * time.Second
	maxLines    = 8
)

type Step struct {
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

type Path struct {
	TCP       *Step `json:"tcp,omitempty"`
	TLS       *Step `json:"tls,omitempty"`
	WebSocket *Step `json:"websocket,omitempty"`
}

type Line struct {
	IP     string `json:"ip"`
	VLESS  Path   `json:"vless"`
	Trojan Path   `json:"trojan"`
}

type Report struct {
	Host      string `json:"host"`
	DNS       Step   `json:"dns"`
	Lines     []Line `json:"lines"`
	Remaining int    `json:"remaining"`
}

type checker struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	probe  func(context.Context, string, netip.Addr, string) Path
}

// CheckWorkersDev evaluates the addresses returned by DNS for a verified
// workers.dev endpoint. The caller supplies the URL of the current deployment.
func CheckWorkersDev(ctx context.Context, endpoint string) (Report, error) {
	return checkEndpoint(ctx, endpoint, false)
}

// CheckVerifiedEndpoint accepts a custom Worker hostname verified by the caller.
func CheckVerifiedEndpoint(ctx context.Context, endpoint string) (Report, error) {
	return checkEndpoint(ctx, endpoint, true)
}

func checkEndpoint(ctx context.Context, endpoint string, custom bool) (Report, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		u.Host != u.Hostname() || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Host == "" || (!custom && !validWorkersHost(u.Hostname())) {
		return Report{}, errors.New("节点线路检测需要已核对的 HTTPS 地址")
	}
	check := checker{lookup: net.DefaultResolver.LookupNetIP, probe: probePath}
	return check.run(ctx, u.Hostname()), nil
}

func (c checker) run(ctx context.Context, host string) Report {
	report := Report{Host: host, Lines: []Line{}}
	started := time.Now()
	dnsCtx, cancel := context.WithTimeout(ctx, dnsTimeout)
	addresses, err := c.lookup(dnsCtx, "ip", host+".")
	cancel()
	report.DNS = result(started, err)
	if err != nil {
		return report
	}
	ips := publicAddresses(addresses)
	if len(ips) == 0 {
		report.DNS.Status = "no_public_ip"
		return report
	}
	if len(ips) > maxLines {
		report.Remaining = len(ips) - maxLines
		ips = ips[:maxLines]
	}
	report.Lines = make([]Line, len(ips))
	var pending sync.WaitGroup
	for i, ip := range ips {
		pending.Add(1)
		go func() {
			defer pending.Done()
			report.Lines[i] = Line{
				IP:     ip.String(),
				VLESS:  c.probe(ctx, host, ip, nodeprofile.VLESSPath),
				Trojan: c.probe(ctx, host, ip, nodeprofile.TrojanPath),
			}
		}()
	}
	pending.Wait()
	sort.SliceStable(report.Lines, func(i, j int) bool {
		a, b := report.Lines[i], report.Lines[j]
		aPassed, aMS := a.score()
		bPassed, bMS := b.score()
		if aPassed == bPassed {
			return aPassed == 2 && aMS < bMS
		}
		return aPassed > bPassed
	})
	return report
}

func (line Line) score() (passed int, ms int64) {
	for _, path := range []Path{line.VLESS, line.Trojan} {
		if path.WebSocket != nil && path.WebSocket.Status == "passed" {
			passed++
			ms += path.TCP.DurationMS + path.TLS.DurationMS + path.WebSocket.DurationMS
		}
	}
	return
}

func probePath(ctx context.Context, host string, ip netip.Addr, path string) Path {
	return probeHTTPS(ctx, host, net.JoinHostPort(ip.String(), "443"), path, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
}

func probeHTTPS(ctx context.Context, host, addr, path string, tlsConfig *tls.Config) (probe Path) {
	ctx, cancel := context.WithTimeout(ctx, pathTimeout)
	defer cancel()
	var dialTCP net.Dialer
	var upgradeStarted time.Time
	dialer := websocket.Dialer{
		NetDialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			started := time.Now()
			raw, err := dialTCP.DialContext(ctx, "tcp", addr)
			tcp := result(started, err)
			probe.TCP = &tcp
			if err != nil {
				return nil, err
			}
			started = time.Now()
			conn := tls.Client(raw, tlsConfig)
			err = conn.HandshakeContext(ctx)
			tlsStep := result(started, err)
			var cert *tls.CertificateVerificationError
			if errors.As(err, &cert) {
				tlsStep.Status = "certificate"
			}
			probe.TLS = &tlsStep
			if err != nil {
				_ = raw.Close()
				return nil, err
			}
			upgradeStarted = time.Now()
			return conn, nil
		},
	}
	target := url.URL{Scheme: "wss", Host: host, Path: path}
	conn, response, err := dialer.DialContext(ctx, target.String(), nil)
	if conn != nil {
		_ = conn.Close()
	}
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if !upgradeStarted.IsZero() {
		ws := result(upgradeStarted, err)
		if response != nil {
			ws.HTTPStatus = response.StatusCode
			switch {
			case response.StatusCode != http.StatusSwitchingProtocols:
				ws.Status = "http_rejected"
			case err != nil:
				ws.Status = "invalid_upgrade"
			}
		}
		probe.WebSocket = &ws
	}
	return probe
}

func result(started time.Time, err error) Step {
	step := Step{Status: "passed", DurationMS: time.Since(started).Milliseconds()}
	var networkErr net.Error
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		step.Status = "cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
		step.Status = "timeout"
	default:
		step.Status = "failed"
	}
	return step
}
