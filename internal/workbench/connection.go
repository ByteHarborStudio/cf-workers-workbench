package workbench

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"
)

// ConnectionCheck checks transport only. No token is read or sent and no
// redirect is followed. An HTTP response is not proof of authorization.
type ConnectionCheck struct {
	Reachable  bool   `json:"reachable"`
	HTTPStatus int    `json:"http_status"`
	Stage      string `json:"stage"`
	DurationMS int64  `json:"duration_ms"`
}

func CheckConnection(ctx context.Context) ConnectionCheck {
	return checkConnection(ctx, NewClient().http)
}

func checkConnection(ctx context.Context, client *http.Client) (result ConnectionCheck) {
	return checkHTTPS(ctx, client, apiOrigin+"/user/tokens/verify", "application/json")
}

// CheckPublicHTTPS sends one anonymous request to an address validated by the caller.
func CheckPublicHTTPS(ctx context.Context, endpoint string) ConnectionCheck {
	return checkHTTPS(ctx, NewClient().http, endpoint, "*/*")
}

func checkHTTPS(ctx context.Context, client *http.Client, endpoint, accept string) (result ConnectionCheck) {
	started := time.Now()
	defer func() { result.DurationMS = time.Since(started).Milliseconds() }()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		result.Stage = "request"
		return
	}
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		result.Reachable = true
		result.HTTPStatus = resp.StatusCode
		result.Stage = "http_response"
		return
	}
	// Never return raw transport errors: URLs, proxy addresses and local path
	// details could be sensitive. Keep diagnostic categories deterministic.
	var dns *net.DNSError
	var netErr net.Error
	var op *net.OpError
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.Is(err, context.Canceled):
		result.Stage = "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		result.Stage = "timeout"
	case errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &invalid):
		result.Stage = "tls"
	case errors.As(err, &dns):
		result.Stage = "dns"
	case errors.As(err, &netErr) && netErr.Timeout():
		result.Stage = "timeout"
	case errors.As(err, &op):
		result.Stage = "connection"
	default:
		result.Stage = "transport"
	}
	return
}
