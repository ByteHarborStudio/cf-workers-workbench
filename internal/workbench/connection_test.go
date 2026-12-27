package workbench

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestConnectionCheckWithoutToken(t *testing.T) {
	tr := testTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != apiOrigin+"/user/tokens/verify" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected request", r.Method, r.URL)
		}
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("unauthorized")), Header: make(http.Header)}, nil
	})
	got := checkConnection(context.Background(), &http.Client{Transport: tr})
	if !got.Reachable || got.HTTPStatus != 401 || got.Stage != "http_response" {
		t.Fatalf("unexpected diagnostic %+v", got)
	}
}

func TestConnectionErrorCategories(t *testing.T) {
	for _, tc := range []struct {
		err   error
		stage string
	}{
		{&net.DNSError{Err: "hidden DNS details", Name: "private"}, "dns"},
		{&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("hidden address")}, "connection"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "cancelled"},
		{errors.New("hidden proxy details"), "transport"},
	} {
		tr := testTransport(func(*http.Request) (*http.Response, error) { return nil, tc.err })
		got := checkConnection(context.Background(), &http.Client{Transport: tr})
		if got.Reachable || got.HTTPStatus != 0 || got.Stage != tc.stage {
			t.Fatalf("expected %s got %+v", tc.stage, got)
		}
	}
}

func TestPublicHTTPSProbeDoesNotFollowRedirectOrSendCredentials(t *testing.T) {
	const endpoint = "https://workbench-test-0123456789abcdef01234567.fixture-account.workers.dev/"
	client := NewClient().http
	client.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.String() != endpoint || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected public probe request")
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://redirect.invalid/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	result := checkHTTPS(context.Background(), client, endpoint, "*/*")
	if !result.Reachable || result.HTTPStatus != http.StatusFound || result.Stage != "http_response" {
		t.Fatalf("unexpected response evidence %+v", result)
	}
}
