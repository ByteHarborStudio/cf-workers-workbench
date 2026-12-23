package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The REST control plane is simulated, but the actual multipart JS is run by
// the installed Cloudflare workerd executable. No cloud calls or credentials.
func actualWorkerResponse(t *testing.T, exe, source, query string) (*http.Response, error) {
	t.Helper()
	if source == "" {
		return nil, fmt.Errorf("no uploaded worker script")
	}
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "worker.js"), []byte(source), 0600); e != nil {
		return nil, e
	}
	config, _ := json.Marshal(map[string]any{"name": "workbench-local-test", "main": "worker.js", "compatibility_date": "2026-12-01", "no_bundle": true})
	if e := os.WriteFile(filepath.Join(dir, "wrangler.json"), config, 0600); e != nil {
		return nil, e
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	addr := l.Addr().String()
	l.Close()
	deadline, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(deadline, exe, "serve", "--socket-addr", "http="+addr, "wrangler.json")
	cmd.Dir = dir
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR"), "TEMP=" + dir, "TMP=" + dir, "PATH=" + filepath.Dir(exe)}
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	client := &http.Client{Timeout: 500 * time.Millisecond, Transport: &http.Transport{Proxy: nil}}
	for deadline.Err() == nil {
		resp, err := client.Get("http://" + addr + "/health?" + query)
		if err == nil {
			body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
			resp.Body.Close()
			if err != nil {
				return nil, err
			}
			t.Logf("actual workerd /health status=%d body=%s", resp.StatusCode, body)
			return &http.Response{StatusCode: resp.StatusCode, Body: io.NopCloser(bytes.NewReader(body)), Header: resp.Header}, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("workerd failed to start before timeout")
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
