package publish

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCustomDomainChecksConflictsAndConfirmsWrite(t *testing.T) {
	const worker = "workbench-test-0123456789abcdef01234567"
	zoneID := strings.Repeat("c", 32)
	const domainID = "dbe10b4b-c17c-4953-b7ea-db600e1787fd"
	const zone = "example.com"
	target := DomainTarget{Zone: "EXAMPLE.COM.", Hostname: "test.example.com"}
	var domains []workerDomain
	var writes int
	var dnsExists bool
	client := newFake(t).client()
	client.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.cloudflare.com" || !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
			t.Fatal("request did not use the authorized Cloudflare API")
		}
		respond := func(value any) (*http.Response, error) {
			payload, _ := json.Marshal(map[string]any{"success": true, "result": value})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
		}
		switch req.URL.Path {
		case "/client/v4/zones":
			if req.Method != "GET" || req.URL.Query().Get("name") != zone || req.URL.Query().Get("account.id") != account {
				t.Fatal("zone was not queried in the expected account")
			}
			return respond([]any{map[string]any{"name": zone, "status": "active", "id": zoneID, "account": map[string]string{"id": account}}})
		case "/client/v4/zones/" + zoneID + "/dns_records":
			if req.Method != "GET" || req.URL.Query().Get("name.exact") != target.Hostname {
				t.Fatal("DNS must only be checked for the exact hostname")
			}
			if dnsExists {
				return respond([]map[string]string{{"name": target.Hostname}})
			}
			return respond([]any{})
		case "/client/v4/accounts/" + account + "/workers/domains":
			switch req.Method {
			case "GET":
				if req.URL.Query().Get("hostname") != target.Hostname {
					t.Fatal("custom domain list must filter by hostname")
				}
				if domains == nil {
					return respond([]any{})
				}
				return respond(domains)
			case "PUT":
				writes++
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["zone_id"] != zoneID || body["hostname"] != target.Hostname || body["service"] != worker ||
					body["enabled"] != true || body["previews_enabled"] != false ||
					body["override_existing_origin"] != nil || body["override_existing_dns_record"] != nil {
					t.Fatal("incorrect or overriding custom domain write")
				}
				domains = []workerDomain{{ID: domainID, ZoneID: zoneID, Hostname: "TEST.EXAMPLE.COM.", Service: worker}}
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{"success":false}`))}, nil
			}
		}
		t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
		return nil, nil
	})

	dnsExists = true
	conflict, err := client.InspectDomain(ctx, target, worker)
	if err != nil || conflict.Status != "dns_conflict" {
		t.Fatalf("existing DNS record was not detected: %v, %v", conflict, err)
	}
	if _, err := client.AttachDomain(ctx, conflict); err == nil || writes != 0 {
		t.Fatal("accepted a conflicting DNS record")
	}
	dnsExists = false
	domains = []workerDomain{{ID: domainID, ZoneID: zoneID, ZoneName: zone, Hostname: target.Hostname, Service: "other-worker"}}
	occupied, err := client.InspectDomain(ctx, target, worker)
	if err != nil || occupied.Status != "occupied" || writes != 0 {
		t.Fatal("a different worker's binding must block the write")
	}
	domains = nil
	ready, err := client.InspectDomain(ctx, target, worker)
	if err != nil || ready.Status != "available" || ready.Zone != zone || writes != 0 {
		t.Fatalf("hostname should be available before binding: %v, %v", ready, err)
	}
	bound, err := client.AttachDomain(ctx, ready)
	if err != nil || bound.Status != "bound" || bound.URL != "https://"+target.Hostname || writes != 1 {
		t.Fatalf("expected a single write with read-only recovery: %v, %v", bound, err)
	}
	domains = append(domains, domains[0])
	reused, err := client.InspectDomain(ctx, target, worker)
	if err != nil || reused.Status != "bound" || writes != 1 {
		t.Fatalf("re-check should recognize the same binding without another write: %v, %v", reused, err)
	}
	domains[1].Service = "other-worker"
	if _, err := client.InspectDomain(ctx, target, worker); err == nil || writes != 1 {
		t.Fatal("accepted inconsistent bindings for one hostname")
	}
	domains = domains[:1]
	disabled := false
	domains[0].Enabled = &disabled
	inactive, err := client.InspectDomain(ctx, target, worker)
	if err != nil || inactive.Status != "occupied" || writes != 1 {
		t.Fatalf("explicitly disabled bindings must stay blocked: %v, %v", inactive, err)
	}
}

func TestCheckDomainRejectsApexOrUnrelatedHostname(t *testing.T) {
	client := newFake(t).client()
	for _, host := range []string{"example.com", "badexample.com", "*.example.com", "https://test.example.com", "test.example.com:443"} {
		if _, err := client.InspectDomain(ctx, DomainTarget{Zone: "example.com", Hostname: host}, "workbench-test-0123456789abcdef01234567"); err == nil {
			t.Fatalf("accepted invalid subdomain %q", host)
		}
	}
}
