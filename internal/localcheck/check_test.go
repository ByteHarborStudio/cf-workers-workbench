package localcheck

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRejectNonWorkerd(t *testing.T) {
	if _, e := Resolve("not-workerd"); e == nil {
		t.Fatal("relative or unrelated executable accepted")
	}
	if _, e := Resolve(os.Getenv("SystemRoot") + "/System32/cmd.exe"); e == nil {
		t.Fatal("unrelated executable accepted")
	}
}
func TestActualLocalHealth(t *testing.T) {
	p := os.Getenv("WORKBENCH_TEST_WORKERD")
	if p == "" {
		t.Skip("official runtime not provided")
	}
	result, e := Run(context.Background(), p)
	if e != nil || !result.Passed || result.HTTPStatus != 200 || !result.Matched {
		t.Fatalf("%+v %v", result, e)
	}
	t.Logf("real workerd: HTTP %d, matched=%t, duration=%d ms", result.HTTPStatus, result.Matched, result.DurationMS)
}
func TestActualDraftPreview(t *testing.T) {
	p := os.Getenv("WORKBENCH_TEST_WORKERD")
	if p == "" {
		t.Skip("official runtime not provided")
	}
	source := "export default { fetch() { return new Response('R04.2 draft preview',{status:201}); } };"
	result, e := PreviewSource(context.Background(), p, source, SmokeCompatibilityDate, "/")
	if e != nil || result.HTTPStatus != 201 || result.Body != "R04.2 draft preview" {
		t.Fatalf("%+v %v", result, e)
	}
	t.Logf("real draft response: HTTP %d %q", result.HTTPStatus, result.Body)
	_, e = PreviewSource(context.Background(), p, source, "2099-01-01", "/")
	if e == nil || !strings.Contains(e.Error(), "最高支持兼容日期") {
		t.Fatalf("expected an unsupported compatibility date error, got %v", e)
	}
}
