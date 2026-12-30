package linecheck

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestNativeSampleChecksAuthMarkerAndMeasuredRegion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		colo  string
		bytes int
		pass  bool
	}{
		{"complete", "HKG", nativeProbeBytes, true},
		{"short", "HKG", nativeProbeBytes / 2, false},
		{"different region", "NRT", nativeProbeBytes, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(nodeprofile.ProbeAuthHeader) != "test-node-secret" ||
					r.URL.Path != nodeprofile.ProbePath || r.URL.Query().Get("bytes") != fmt.Sprint(nativeProbeBytes) ||
					r.Header.Get("Accept-Encoding") != "identity" {
					http.Error(w, "wrong probe request", http.StatusBadRequest)
					return
				}
				w.Header().Set(nodeprofile.ProbeHeader, nodeprofile.ProbeVersion)
				w.Header().Set("CF-Ray", "0123456789abcdef-"+tc.colo)
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(bytes.Repeat([]byte{0}, tc.bytes))
			}))
			defer service.Close()
			endpoint, err := url.Parse(service.URL + nodeprofile.ProbePath)
			if err != nil {
				t.Fatal(err)
			}
			rate, status := sampleNativeResponse(context.Background(), service.Client(), *endpoint, "test-node-secret", "HKG")
			if status != http.StatusOK || (rate > 0) != tc.pass {
				t.Fatalf("native probe measured %d B/s with status %d", rate, status)
			}
		})
	}
}
