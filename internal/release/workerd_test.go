package release

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/localcheck"
)

// The REST control plane is simulated, but the actual multipart JS is run by
// the installed Cloudflare workerd executable. No cloud calls or credentials.
func actualWorkerResponse(t *testing.T, ctx context.Context, exe, source, route string) (*http.Response, error) {
	t.Helper()
	result, err := localcheck.PreviewSource(ctx, exe, source, healthCompatibilityDate, route)
	if err != nil {
		t.Logf("actual workerd /health failed: %v", err)
		return nil, err
	}
	t.Logf("actual workerd /health status=%d body=%s", result.HTTPStatus, result.Body)
	return &http.Response{StatusCode: result.HTTPStatus, Body: io.NopCloser(strings.NewReader(result.Body)), Header: make(http.Header)}, nil
}
func TestRealWorkerdVersionCycle(t *testing.T) {
	exe := os.Getenv("WORKBENCH_TEST_WORKERD")
	if exe == "" {
		t.Skip("set WORKBENCH_TEST_WORKERD to the local official runtime")
	}
	f := cloud(t)
	f.runtime = exe
	c, s := open(t, filepath.Join(t.TempDir(), "release.sqlite"), f)
	defer s.Close()
	a, e := deploy(t, c)
	if e != nil {
		t.Fatal(e)
	}
	status(t, a, "verified")
	v := a.Task.Version
	b, e := deploy(t, c)
	if e != nil {
		t.Fatal(e)
	}
	status(t, b, "verified")
	if b.Task.Version == v {
		t.Fatal("version reused")
	}
	p := plan(t, c, "rollback", v)
	r, e := c.Execute(ctx, p.ID, p.Digest)
	if e != nil {
		t.Fatal(e)
	}
	status(t, r, "verified")
	if f.active.Version != v || f.writes != 5 {
		t.Fatal("incorrect real-runtime test rollback")
	}
}
