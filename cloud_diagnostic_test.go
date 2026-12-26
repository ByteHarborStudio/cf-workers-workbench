package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

func TestCloudDiagnosticReport(t *testing.T) {
	for _, test := range []struct {
		name   string
		result workbench.ConnectionCheck
		code   int
	}{
		{"http-response", workbench.ConnectionCheck{Reachable: true, HTTPStatus: 400, Stage: "http_response"}, 0},
		{"connection-failure", workbench.ConnectionCheck{Stage: "connection"}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cloud report.json")
			check := func(context.Context) workbench.ConnectionCheck { return test.result }
			if code := runCloudDiagnostic(path, check); code != test.code {
				t.Fatalf("exit code = %d, want %d", code, test.code)
			}
			if code := runCloudDiagnostic(path, func(context.Context) workbench.ConnectionCheck {
				t.Fatal("an existing report must prevent a new connection check")
				return workbench.ConnectionCheck{}
			}); code != 2 {
				t.Fatalf("existing report exit code = %d, want 2", code)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var result workbench.ConnectionCheck
			if err := json.Unmarshal(body, &result); err != nil || result != test.result {
				t.Fatalf("report = %+v, error = %v, want %+v", result, err, test.result)
			}
		})
	}
}
