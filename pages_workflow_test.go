package main

import (
	"context"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

type observedPages struct {
	t       *testing.T
	project publish.PagesProject
}

func TestPagesConfirmationUsesTheCurrentAccountAndPlan(t *testing.T) {
	scope, cancel := context.WithCancel(context.Background())
	defer cancel()
	workflow := &pagesWorkflow{scope: scope, view: pagesWorkflowView{Plan: "current-plan"}}
	if err := workflow.checkConfirmation(scope, "current-plan", true); err != nil {
		t.Fatalf("the current plan was rejected: %v", err)
	}
	for _, attempt := range []struct {
		scope     context.Context
		plan      string
		confirmed bool
	}{
		{scope, "current-plan", false},
		{scope, "old-plan", true},
		{scope, "", true},
		{context.Background(), "current-plan", true},
	} {
		if err := workflow.checkConfirmation(attempt.scope, attempt.plan, attempt.confirmed); err == nil {
			t.Fatal("accepted a deployment without a matching active confirmation")
		}
	}
	cancel()
	if err := workflow.checkConfirmation(scope, "current-plan", true); err == nil {
		t.Fatal("accepted a plan after the account session ended")
	}
}

func TestPagesVerifiedDraftUsesCurrentScopedResult(t *testing.T) {
	scope, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := &subscription.Service{}
	t.Cleanup(service.Close)
	const link = "trojan://test-password@verified.example:443?type=ws&security=tls&path=%2Ftrojan#Verified"
	preview, err := service.Inspect(link)
	if err != nil {
		t.Fatal(err)
	}
	state, err := service.Publish(link, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	workflow := pagesWorkflow{scope: scope, sub: service,
		view: pagesWorkflowView{Stage: "complete", Subscription: &state}}
	draft, err := workflow.verifiedDraft(scope, state.Version)
	if err != nil || draft != link {
		t.Fatalf("verified subscription could not be loaded: %v", err)
	}
	if _, err := workflow.verifiedDraft(context.Background(), state.Version); err == nil {
		t.Fatal("another account session loaded the verified subscription")
	}
	if _, err := workflow.verifiedDraft(scope, state.Version+1); err == nil {
		t.Fatal("an unrecognized subscription version was accepted")
	}
	workflow.view.Running = true
	if _, err := workflow.verifiedDraft(scope, state.Version); err == nil {
		t.Fatal("the previous result was offered while a new verification was running")
	}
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
