package localcheck

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestNativeProbeRunsInWorkerd(t *testing.T) {
	runtime := os.Getenv("WORKBENCH_TEST_WORKERD")
	if runtime == "" {
		t.Skip("WORKBENCH_TEST_WORKERD is not configured")
	}
	key, source, err := nodeprofile.New()
	if err != nil {
		t.Fatal(err)
	}
	status, _, err := runWorker(context.Background(), runtime, source, SmokeCompatibilityDate, nodeprofile.ProbePath+"?bytes=1024")
	if err != nil || status != http.StatusForbidden {
		t.Fatalf("anonymous probe: status %d, %v", status, err)
	}
	// Add a fixture entry that supplies the ephemeral test credential on loopback.
	fixture := strings.Replace(source, "\nexport default {", "\nconst deployedWorker = {", 1)
	fixture += fmt.Sprintf("\nexport default { fetch(request) { return deployedWorker.fetch(new Request(request.url, { headers: { %q: %q } })); } };\n", nodeprofile.ProbeAuthHeader, key)
	status, payload, err := runWorker(context.Background(), runtime, fixture, SmokeCompatibilityDate, nodeprofile.ProbePath+"?bytes=1024")
	if err != nil || status != http.StatusOK || len(payload) != 1024 {
		t.Fatalf("authorized probe: status %d, bytes %d, %v", status, len(payload), err)
	}
	status, _, err = runWorker(context.Background(), runtime, fixture, SmokeCompatibilityDate, nodeprofile.ProbePath+"?bytes=2097152")
	if err != nil || status != http.StatusBadRequest {
		t.Fatalf("oversized probe: status %d, %v", status, err)
	}
}
