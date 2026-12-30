package main

import (
	"context"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
)

type observedPages struct {
	t       *testing.T
	project publish.PagesProject
}

func (p observedPages) PagesProject(context.Context, string) (publish.PagesProject, error) {
	return p.project, nil
}

func (p observedPages) CreatePagesProject(context.Context, string) (publish.PagesProject, error) {
	p.t.Fatal("uncertain creation was replayed")
	return publish.PagesProject{}, nil
}

func (p observedPages) DeployPages(context.Context, string, string, string) (publish.PagesDeployment, error) {
	p.t.Fatal("uncertain deployment was replayed")
	return publish.PagesDeployment{}, nil
}

func TestPagesResumeObservesWithoutReplayingWrites(t *testing.T) {
	deployed := publish.PagesDeployment{ID: "known", Environment: "production"}
	deployed.LatestStage.Status = "success"
	deployed.Trigger.Metadata.CommitMessage = "my-plan"
	cloud := observedPages{t: t, project: publish.PagesProject{ID: "pages-id", Latest: deployed, Canonical: deployed}}
	workflow := &pagesWorkflow{
		projectID: "pages-id", createSent: true, deploySent: true,
		view: pagesWorkflowView{Project: "workbench-pages-abcdef012345", Plan: "my-plan"},
	}
	if err := workflow.deploy(context.Background(), cloud); err != nil || workflow.view.Deployment != deployed.ID {
		t.Fatalf("the prior deployment was not recovered: %+v, %v", workflow.view, err)
	}
	cloud.project.Latest.Trigger.Metadata.CommitMessage = "different-plan"
	if err := workflow.deploy(context.Background(), cloud); err == nil {
		t.Fatal("an unrelated deployment was accepted")
	}
}
