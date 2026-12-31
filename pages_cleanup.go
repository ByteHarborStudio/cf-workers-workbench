package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
)

// The app operation gate serializes reads and writes to this selection.
type pagesCleanupSelection struct {
	scope   context.Context
	targets map[string]publish.DemoPagesTarget
}

func (a *App) ListDemoPagesProjects() ([]publish.DemoPagesTarget, error) {
	done, err := a.begin()
	if err != nil {
		return nil, err
	}
	defer done()
	a.pagesCleanup = pagesCleanupSelection{}
	scope, cloud, err := a.pagesSession()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(scope, 45*time.Second)
	defer cancel()
	targets, err := cloud.ListDemoPagesTargets(ctx)
	if err != nil {
		return nil, err
	}
	chosen := make(map[string]publish.DemoPagesTarget, len(targets))
	for _, target := range targets {
		chosen[target.ProjectID] = target
	}
	a.pagesCleanup = pagesCleanupSelection{scope: scope, targets: chosen}
	return targets, nil
}

func (a *App) DeleteDemoPagesProject(projectID string, confirmed bool) error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	scope, cloud, err := a.pagesSession()
	if err != nil {
		return err
	}
	target, listed := a.pagesCleanup.targets[projectID]
	switch {
	case !confirmed:
		return errors.New("请先确认选中项目的删除操作")
	case !listed || a.pagesCleanup.scope != scope || scope.Err() != nil:
		return errors.New("清理列表或账户已变化，请刷新后重新选择")
	}
	// A failed or ambiguous delete requires the user to refresh before retrying.
	delete(a.pagesCleanup.targets, projectID)
	ctx, cancel := context.WithTimeout(scope, time.Minute)
	defer cancel()
	if err := cloud.DeleteDemoPagesTarget(ctx, target); err != nil {
		return err
	}
	a.pages.clearRemovedProject(scope, target)
	return nil
}

func (p *pagesWorkflow) clearRemovedProject(scope context.Context, target publish.DemoPagesTarget) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.scope != scope || p.view.Project != target.Name || p.projectID != target.ProjectID {
		return
	}
	p.closeSubscription()
	p.key, p.source, p.projectID = uuid.Nil, "", ""
	p.createSent, p.deploySent = false, false
	p.view = pagesWorkflowView{}
}
