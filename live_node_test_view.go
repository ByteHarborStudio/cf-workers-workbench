package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

type liveNodeRow struct {
	Name     string                 `json:"name"`
	IP       string                 `json:"ip"`
	Original string                 `json:"original_ip"`
	Protocol string                 `json:"protocol"`
	State    string                 `json:"state"`
	Result   linecheck.PinnedResult `json:"result"`
}

type liveNodeSnapshot struct {
	Enabled   bool              `json:"enabled"`
	Running   bool              `json:"running"`
	EndedAt   string            `json:"ended_at"`
	Rows      []liveNodeRow     `json:"rows"`
	Preferred *liveIPPreference `json:"preferred,omitempty"`
}

type liveNodeTest struct {
	mu        sync.Mutex
	nodes     []nodeprofile.WSNode
	original  []string
	preferred *liveIPPreference
	report    string
	view      liveNodeSnapshot
}

func openLiveNodeTest(filename, report string) (*liveNodeTest, error) {
	if !filepath.IsAbs(filename) || !filepath.IsAbs(report) || filepath.Clean(filename) == filepath.Clean(report) {
		return nil, errors.New("节点文件和报告需要使用不同的绝对路径")
	}
	input, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	raw, err := io.ReadAll(io.LimitReader(input, (256<<10)+1))
	if err != nil {
		return nil, err
	}
	nodes, err := subscription.WebSocketNodes(string(raw))
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 || len(nodes) > 24 {
		return nil, errors.New("现场实测支持 1 至 24 条节点")
	}
	test := &liveNodeTest{nodes: nodes, report: report}
	for _, node := range nodes {
		test.original = append(test.original, node.Server)
	}
	test.reset()
	return test, nil
}

func (t *liveNodeTest) reset() {
	t.view = liveNodeSnapshot{Enabled: true, Rows: make([]liveNodeRow, len(t.nodes))}
	for i, node := range t.nodes {
		t.view.Rows[i] = liveNodeRow{Name: node.Name, IP: node.Server, Original: t.original[i], Protocol: node.Protocol, State: "ready"}
	}
}

func (a *App) GetLiveNodeTest() liveNodeSnapshot {
	if a.liveTest == nil {
		return liveNodeSnapshot{}
	}
	return a.liveTest.snapshot()
}

func (t *liveNodeTest) snapshot() liveNodeSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	view := t.view
	view.Rows = append([]liveNodeRow(nil), view.Rows...)
	if t.preferred != nil {
		copy := *t.preferred
		copy.Results = append([]linecheck.PreferredIPResult(nil), t.preferred.Results...)
		view.Preferred = &copy
	}
	return view
}

func (a *App) StartLiveNodeTest() error {
	t := a.liveTest
	if t == nil {
		return errors.New("没有已加载的实测节点")
	}
	t.mu.Lock()
	if t.preferred != nil && t.preferred.Running {
		t.mu.Unlock()
		return errors.New("请等待优选 IP 实测完成")
	}
	if t.view.Running {
		t.mu.Unlock()
		return nil
	}
	t.reset()
	t.view.Running = true
	t.mu.Unlock()
	go t.run(a.appContext())
	return nil
}

func (t *liveNodeTest) run(ctx context.Context) {
	for i, node := range t.nodes {
		if ctx.Err() != nil {
			break
		}
		t.mu.Lock()
		t.view.Rows[i].State = "running"
		t.mu.Unlock()
		result := linecheck.VerifyPinnedNode(ctx, node)
		t.mu.Lock()
		t.view.Rows[i].Result = result
		t.view.Rows[i].State = "complete"
		t.mu.Unlock()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.view.Running = false
	t.view.EndedAt = time.Now().Format(time.RFC3339)
	body, err := json.MarshalIndent(t.view, "", "  ")
	if err == nil {
		_ = os.WriteFile(t.report, body, 0600)
	}
}
