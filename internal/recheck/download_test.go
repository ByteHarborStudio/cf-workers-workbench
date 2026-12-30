package recheck

import (
	"context"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

func TestDownloadCanBeCanceledAndKeepsCredentialFreeHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recheck.sqlite")
	source := func() (int, []subscription.RecheckTarget, error) {
		return 7, []subscription.RecheckTarget{{
			Node:    subscription.Node{Endpoint: "node.example:443", Label: "sample", Protocol: "TROJAN"},
			Profile: &nodeprofile.WSNode{Server: "node.example", Credential: "test-node-credential"},
		}}, nil
	}
	started := make(chan struct{}, 1)
	open := func() *Monitor {
		t.Helper()
		m, err := Open(context.Background(), path, source, nil)
		if err != nil {
			t.Fatal(err)
		}
		m.downloadProbe = func(ctx context.Context, node nodeprofile.WSNode, endpoint url.URL) linecheck.DownloadReport {
			if node.Credential != "test-node-credential" || endpoint.Query().Get("token") != "test-url-token" {
				t.Error("the selected node or requested file was lost")
			}
			started <- struct{}{}
			<-ctx.Done()
			return linecheck.DownloadReport{Outcome: "canceled", Bytes: 10, Samples: []linecheck.DownloadSample{{Bytes: 10}}}
		}
		t.Cleanup(m.Close)
		return m
	}
	first, other := open(), open()
	const address = "https://files.example/test.bin?token=test-url-token"
	if err := first.StartDownload(7, 0, "https://127.0.0.1/test.bin"); err == nil {
		t.Fatal("local download destination was accepted")
	}
	if err := first.StartDownload(6, 0, address); err == nil {
		t.Fatal("stale subscription version was accepted")
	}
	if err := first.StartDownload(7, 0, address); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, started)
	if err := other.Start(); err == nil {
		t.Fatal("a recheck overlapped the shared download lease")
	}
	if err := other.StartDownload(7, 0, address); err == nil {
		t.Fatal("a second monitor acquired the download lease")
	}
	if err := other.CancelDownload(); err == nil {
		t.Fatal("another instance canceled the running download")
	}
	if err := first.CancelDownload(); err != nil {
		t.Fatal(err)
	}
	first.Close()
	status, err := other.Status()
	if err != nil || status.Download.Running || len(status.Download.History) != 1 {
		t.Fatalf("completed download did not persist: %+v, %v", status, err)
	}
	record := status.Download.History[0]
	if record.Outcome != "canceled" || record.Bytes != 10 || record.Source != "files.example" || record.Version != 7 || status.Download.Notice != "" {
		t.Fatalf("incorrect persisted result: %+v", record)
	}
	if lease, err := other.store.claim(other.ctx, time.Now(), 7, true); lease == 0 || err != nil {
		t.Fatalf("download did not release the recheck lease: %d, %v", lease, err)
	}
	if err := other.StartDownload(7, 0, address); err == nil {
		t.Fatal("a download overlapped an existing recheck lease")
	}
}
