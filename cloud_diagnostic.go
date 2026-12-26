package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

// runCloudDiagnostic is independent of the WebView and the local databases.
// Exit codes distinguish an HTTP response, a connection failure, and a report error.
func runCloudDiagnostic(path string, check func(context.Context) workbench.ConnectionCheck) int {
	if !filepath.IsAbs(path) {
		return 2
	}
	report, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 2
	}
	result := check(context.Background())
	encodeErr := json.NewEncoder(report).Encode(result)
	closeErr := report.Close()
	if encodeErr != nil || closeErr != nil {
		return 2
	}
	if !result.Reachable {
		return 1
	}
	return 0
}
