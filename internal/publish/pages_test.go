package publish

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func TestPagesDirectUploadContract(t *testing.T) {
	const name = "workbench-pages-012345abcdef"
	const marker = "workbench-pages-0123456789abcdef01234567"
	const source = "export default { fetch() { return new Response('ok'); } };"
	cloud, err := NewCloud(account, strings.Repeat("x", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	cloud.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.cloudflare.com" || req.Method != http.MethodPost ||
			req.URL.Path != "/client/v4/accounts/"+account+"/pages/projects/"+name+"/deployments" {
			t.Fatalf("unexpected Pages deployment request: %s %s", req.Method, req.URL.Path)
		}
		media, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
		if err != nil || media != "multipart/form-data" {
			t.Fatalf("invalid upload form: %v", err)
		}
		form, err := multipart.NewReader(req.Body, params["boundary"]).ReadForm(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		defer form.RemoveAll()
		for key, expected := range map[string]string{"manifest": "{}", "branch": "main", "commit_message": marker} {
			if values := form.Value[key]; len(values) != 1 || values[0] != expected {
				t.Fatalf("missing deployment field %s", key)
			}
		}
		routes := form.File["_routes.json"]
		bundle := form.File["_worker.bundle"]
		if len(routes) != 1 || routes[0].Filename != "_routes.json" || len(bundle) != 1 {
			t.Fatal("missing named Worker bundle or routes file")
		}
		file, err := bundle[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		_, bundleParams, err := mime.ParseMediaType(bundle[0].Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		inner, err := multipart.NewReader(file, bundleParams["boundary"]).ReadForm(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		defer inner.RemoveAll()
		var metadata map[string]any
		if json.Unmarshal([]byte(inner.Value["metadata"][0]), &metadata) != nil || metadata["main_module"] != "_worker.js" {
			t.Fatal("bundle has no module entry point")
		}
		module := inner.File["_worker.js"][0]
		moduleFile, err := module.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer moduleFile.Close()
		content, err := io.ReadAll(moduleFile)
		if err != nil || string(content) != source || module.Header.Get("Content-Type") != "application/javascript+module" {
			t.Fatal("bundle did not contain the expected source")
		}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(
			`{"success":true,"result":{"id":"test-deployment","environment":"production"}}`))}, nil
	})
	deployment, err := cloud.DeployPages(ctx, name, marker, source)
	if err != nil || deployment.ID != "test-deployment" {
		t.Fatalf("wrong deployment response: %+v, %v", deployment, err)
	}
}
