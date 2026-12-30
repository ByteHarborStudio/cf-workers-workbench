package publish

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestSubscriptionWorkerCreatesSQLiteNamespaceAndSecret(t *testing.T) {
	const worker = "workbench-sub-0123456789abcdef01234567"
	secret := strings.Repeat("f", 64)
	cloud, err := NewCloud(account, strings.Repeat("x", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	cloud.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/workers/scripts") {
			return subscriptionTestResponse(`[]`), nil
		}
		if req.Method != http.MethodPut || !strings.HasSuffix(req.URL.Path, "/workers/scripts/"+worker) ||
			req.Header.Get("If-None-Match") != "*" {
			t.Fatalf("unexpected Worker upload request: %s %s", req.Method, req.URL.Path)
		}
		_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		form, err := multipart.NewReader(req.Body, params["boundary"]).ReadForm(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		defer form.RemoveAll()
		data, err := form.File["metadata"][0].Open()
		if err != nil {
			t.Fatal(err)
		}
		defer data.Close()
		var metadata struct {
			Main       string              `json:"main_module"`
			Bindings   []map[string]string `json:"bindings"`
			Migrations struct {
				Tag   string                `json:"new_tag"`
				Steps []map[string][]string `json:"steps"`
			}
		}
		if err := json.NewDecoder(data).Decode(&metadata); err != nil {
			t.Fatal(err)
		}
		want := []map[string]string{
			{"type": "durable_object_namespace", "name": "SUBSCRIPTION", "class_name": "SubscriptionStore"},
			{"type": "secret_text", "name": "ADMIN_SECRET", "text": secret},
		}
		if metadata.Main != "index.mjs" || !reflect.DeepEqual(metadata.Bindings, want) ||
			metadata.Migrations.Tag != "v1" || !reflect.DeepEqual(metadata.Migrations.Steps,
			[]map[string][]string{{"new_sqlite_classes": {"SubscriptionStore"}}}) {
			t.Fatal("subscription deploy did not include the expected bindings and SQLite migration")
		}
		if len(form.File["index.mjs"]) != 1 || len(form.File["subscription.mjs"]) != 1 {
			t.Fatal("subscription upload lost its companion module")
		}
		return subscriptionTestResponse(`{"id":"` + worker + `"}`), nil
	})
	if err := cloud.CreateSubscriptionWorker(ctx, worker, secret, "entry module", "service module"); err != nil || calls != 2 {
		t.Fatalf("expected one collision check and one upload, got %d calls: %v", calls, err)
	}
}

func TestSubscriptionWorkerRejectsExistingScript(t *testing.T) {
	const worker = "workbench-sub-0123456789abcdef01234567"
	cloud, err := NewCloud(account, strings.Repeat("x", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	cloud.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			t.Fatal("attempted to overwrite an existing subscription Worker")
		}
		return subscriptionTestResponse(`[{"id":"` + worker + `"}]`), nil
	})
	if err := cloud.CreateSubscriptionWorker(ctx, worker, strings.Repeat("f", 64), "entry", "service"); err == nil {
		t.Fatal("existing subscription Worker was accepted")
	}
}

func subscriptionTestResponse(result string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"result":` + result + `}`))}
}
