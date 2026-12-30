package main

import (
	"errors"

	"github.com/webhuage-debug/cf-workers-workbench/internal/draft"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

type NodeDraftEntry struct {
	draft.Summary
	Worker string `json:"worker,omitempty"`
}

type NodeDrafts struct {
	Active  []NodeDraftEntry `json:"active"`
	Removed []NodeDraftEntry `json:"removed"`
}

func (a *App) PrepareNativeProbeUpdate(id string, revision int64, key string) (draft.Draft, error) {
	done, err := a.begin()
	if err != nil {
		return draft.Draft{}, err
	}
	defer done()
	ctx := a.appContext()
	current, err := a.drafts.Get(ctx, id)
	if err != nil {
		return draft.Draft{}, err
	}
	if current.Revision != revision {
		return draft.Draft{}, errors.New("草稿已经改变，请重新打开")
	}
	source, err := nodeprofile.AddNativeProbe(key, current.Source)
	if err != nil {
		return draft.Draft{}, err
	}
	if source == current.Source {
		return current, nil
	}
	return a.drafts.Save(ctx, id, revision, current.Name, source, current.CompatibilityDate)
}

func (a *App) ListNodeDrafts() (NodeDrafts, error) {
	active, err := a.drafts.List(a.appContext())
	if err != nil {
		return NodeDrafts{}, err
	}
	removed, err := a.drafts.ListRemovedNodes(a.appContext())
	if err != nil {
		return NodeDrafts{}, err
	}
	var workers map[string]string
	if ctx, controller, err := a.publishSession(); err == nil {
		workers, err = controller.Store.LocalWorkers(ctx, controller.Account)
		if err != nil {
			return NodeDrafts{}, err
		}
	}
	summarize := func(drafts []draft.Summary) []NodeDraftEntry {
		entries := make([]NodeDraftEntry, 0, len(drafts))
		for _, item := range drafts {
			if item.IsNode {
				entries = append(entries, NodeDraftEntry{Summary: item, Worker: workers[item.ID]})
			}
		}
		return entries
	}
	return NodeDrafts{Active: summarize(active), Removed: summarize(removed)}, nil
}

func (a *App) RemoveNodeDraft(id string, revision int64) error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	return a.drafts.RemoveNode(a.appContext(), id, revision)
}

func (a *App) RestoreNodeDraft(id string) error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	return a.drafts.RestoreNode(a.appContext(), id)
}
