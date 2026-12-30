package main

import (
	"context"
	"errors"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
)

type liveIPPreference struct {
	Node    int                           `json:"node"`
	Running bool                          `json:"running"`
	Error   string                        `json:"error,omitempty"`
	Results []linecheck.PreferredIPResult `json:"results,omitempty"`
}

func (a *App) StartLiveIPPreference(index int, input string) error {
	t := a.liveTest
	if t == nil {
		return errors.New("没有已加载的实测节点")
	}
	t.mu.Lock()
	if err := t.canChangeLiveIP(index); err != nil {
		t.mu.Unlock()
		return err
	}
	node := t.nodes[index]
	addresses := append([]string(nil), t.original...)
	t.preferred = &liveIPPreference{Node: index, Running: true}
	t.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(a.appContext(), 60*time.Second)
		defer cancel()
		ips, err := linecheck.PreferredIPs(ctx, node.Server, addresses, input)
		var results []linecheck.PreferredIPResult
		if err == nil {
			results = linecheck.MeasurePreferredIPs(ctx, node, ips)
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		t.preferred.Results = results
		t.preferred.Running = false
		if err != nil {
			t.preferred.Error = err.Error()
		}
	}()
	return nil
}

func (a *App) ApplyLivePreferredIP(index int, ip string) error {
	t := a.liveTest
	if t == nil {
		return errors.New("没有已加载的实测节点")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.canChangeLiveIP(index); err != nil {
		return err
	}
	if t.preferred != nil && t.preferred.Node == index {
		for _, result := range t.preferred.Results {
			if result.IP == ip && result.Stable {
				t.setLiveIP(index, ip)
				return nil
			}
		}
	}
	return errors.New("请选择本轮三次均通过且机房一致的 IP")
}

func (a *App) RestoreLiveNodeIP(index int) error {
	t := a.liveTest
	if t == nil {
		return errors.New("没有已加载的实测节点")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.canChangeLiveIP(index); err != nil {
		return err
	}
	t.setLiveIP(index, t.original[index])
	return nil
}

func (a *App) LiveNodeLink(index int) (string, error) {
	t := a.liveTest
	if t == nil {
		return "", errors.New("没有已加载的实测节点")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.canChangeLiveIP(index); err != nil {
		return "", err
	}
	return t.nodes[index].Link(), nil
}

func (t *liveNodeTest) canChangeLiveIP(index int) error {
	if index < 0 || index >= len(t.nodes) {
		return errors.New("请选择要实测的节点")
	}
	if t.view.Running || t.preferred != nil && t.preferred.Running {
		return errors.New("请等待本轮实测完成")
	}
	return nil
}

func (t *liveNodeTest) setLiveIP(index int, ip string) {
	if t.nodes[index].Server == ip {
		return
	}
	t.nodes[index].Server = ip
	row := &t.view.Rows[index]
	row.IP = ip
	row.State = "ready"
	row.Result = linecheck.PinnedResult{}
	t.view.EndedAt = ""
}
