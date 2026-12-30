package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

//go:embed subscription-worker/index.mjs
var subscriptionWorkerIndex string

//go:embed subscription-worker/subscription.mjs
var subscriptionWorkerSource string

//go:embed subscription-worker/pages.mjs
var subscriptionPagesSource string

type subscriptionProvisionView struct {
	Origin  string                   `json:"origin"`
	Secret  string                   `json:"secret"`
	Worker  string                   `json:"worker"`
	Pages   string                   `json:"pages"`
	Stage   string                   `json:"stage"`
	Message string                   `json:"message,omitempty"`
	Cloud   *subscription.CloudState `json:"cloud,omitempty"`
}

// The operation gate serializes access to the current account's plan.
type subscriptionProvision struct {
	scope                      context.Context
	worker, pages, marker      string
	secret, projectID          string
	workerSent, workerVerified bool
	pagesSent, deploySent      bool
}

func (a *App) ProvisionCloudSubscription(confirmed bool) (subscriptionProvisionView, error) {
	if !confirmed {
		return subscriptionProvisionView{}, errors.New("请确认在当前账户开通隔离订阅服务")
	}
	done, err := a.begin()
	if err != nil {
		return subscriptionProvisionView{}, err
	}
	defer done()
	scope, _, cloud, err := a.service.PublishSession()
	if err != nil {
		return subscriptionProvisionView{}, err
	}
	if a.provision.scope != scope {
		a.provision, err = newSubscriptionProvision(scope)
		if err != nil {
			return subscriptionProvisionView{}, err
		}
	}
	ctx, cancel := context.WithTimeout(scope, 2*time.Minute)
	defer cancel()
	view := a.provision.advance(ctx, cloud)
	if scope.Err() != nil {
		return subscriptionProvisionView{}, errors.New("账户状态已变化，请重新确认")
	}
	return view, nil
}

func newSubscriptionProvision(scope context.Context) (subscriptionProvision, error) {
	var id [18]byte
	var key [32]byte
	if _, err := rand.Read(id[:]); err != nil {
		return subscriptionProvision{}, err
	}
	if _, err := rand.Read(key[:]); err != nil {
		return subscriptionProvision{}, err
	}
	return subscriptionProvision{
		scope: scope, worker: "workbench-sub-" + hex.EncodeToString(id[6:]),
		pages:  "workbench-pages-" + hex.EncodeToString(id[:6]),
		marker: "workbench-pages-" + hex.EncodeToString(id[6:]),
		secret: hex.EncodeToString(key[:]),
	}, nil
}

func (p *subscriptionProvision) advance(ctx context.Context, cloud *publish.Cloud) (view subscriptionProvisionView) {
	view = subscriptionProvisionView{
		Origin: "https://" + p.pages + ".pages.dev", Secret: p.secret, Worker: p.worker, Pages: p.pages,
	}
	fail := func(stage string, err error) subscriptionProvisionView {
		view.Stage, view.Message = stage, err.Error()
		return view
	}
	if !p.workerVerified {
		if err := p.prepareWorker(ctx, cloud); err != nil {
			return fail("worker", err)
		}
	}
	if err := p.preparePages(ctx, cloud); err != nil {
		return fail("pages", err)
	}
	remote, err := subscription.NewRemote(view.Origin, view.Secret)
	if err != nil {
		return fail("verify", err)
	}
	for attempt := 0; attempt < 5; attempt++ {
		status, err := remote.Status(ctx)
		if err == nil {
			view.Stage, view.Cloud = "ready", &status
			return view
		}
		if attempt == 4 || waitPages(ctx, 2*time.Second) != nil {
			return fail("verify", fmt.Errorf("公网订阅接口尚未通过验证：%w", err))
		}
	}
	return view
}

func (p *subscriptionProvision) prepareWorker(ctx context.Context, cloud *publish.Cloud) error {
	if p.workerSent {
		if err := cloud.ConfirmSubscriptionWorker(ctx, p.worker); err != nil {
			return fmt.Errorf("订阅 Worker 创建结果待核对：%w", err)
		}
	} else {
		if err := cloud.CheckPages(ctx); err != nil {
			return fmt.Errorf("无法读取 Pages 项目，请核对当前账户权限：%w", err)
		}
		p.workerSent = true
		err := cloud.CreateSubscriptionWorker(ctx, p.worker, p.secret, subscriptionWorkerIndex, subscriptionWorkerSource)
		if err != nil {
			p.workerSent = !publish.SubscriptionWriteRejected(err)
			return fmt.Errorf("订阅 Worker 创建未确认：%w", err)
		}
	}
	p.workerVerified = true
	return nil
}

func (p *subscriptionProvision) preparePages(ctx context.Context, cloud *publish.Cloud) error {
	project, err := cloud.PagesProject(ctx, p.pages)
	if !p.pagesSent {
		if !publish.PagesProjectMissing(err) {
			if err != nil {
				return err
			}
			return errors.New("订阅 Pages 项目名称已存在")
		}
		p.pagesSent = true
		project, err = cloud.CreateSubscriptionPages(ctx, p.pages, p.worker)
		if err != nil {
			p.pagesSent = !publish.SubscriptionWriteRejected(err)
			return fmt.Errorf("订阅 Pages 项目创建未确认：%w", err)
		}
		// Fetch the project again before uploading to verify the saved binding.
		p.projectID = project.ID
		project, err = cloud.PagesProject(ctx, p.pages)
	}
	if err != nil {
		return err
	}
	if err := p.checkPagesBinding(project); err != nil {
		return err
	}
	p.projectID = project.ID
	if !p.deploySent {
		if project.Latest.ID != "" {
			return errors.New("订阅 Pages 项目已有其他部署")
		}
		p.deploySent = true
		_, err := cloud.DeploySubscriptionPages(ctx, p.pages, p.marker, p.worker, subscriptionPagesSource)
		if err != nil {
			p.deploySent = !publish.SubscriptionWriteRejected(err)
			return fmt.Errorf("订阅 Pages 部署未确认：%w", err)
		}
	}
	for attempt := 0; attempt < 12; attempt++ {
		project, err = cloud.PagesProject(ctx, p.pages)
		if err != nil {
			return err
		}
		if err := p.checkPagesBinding(project); err != nil {
			return err
		}
		latest := project.Latest
		if latest.ID != "" && latest.Trigger.Metadata.CommitMessage != p.marker {
			return errors.New("订阅 Pages 最新部署与开通计划不匹配")
		}
		if latest.LatestStage.Status == "failure" {
			return errors.New("订阅 Pages 部署失败，请查看该项目的部署日志")
		}
		if latest.ID != "" && project.Canonical.ID == latest.ID &&
			latest.Environment == "production" && latest.LatestStage.Status == "success" {
			return nil
		}
		if err := waitPages(ctx, 2*time.Second); err != nil {
			return err
		}
	}
	return errors.New("订阅 Pages 部署仍在生效，可以继续核对")
}

func (p *subscriptionProvision) checkPagesBinding(project publish.PagesProject) error {
	if (p.projectID != "" && p.projectID != project.ID) ||
		project.DeploymentConfigs.Production.Services[publish.SubscriptionServiceBinding].Service != p.worker {
		return errors.New("订阅 Pages 项目归属或 Worker 绑定与开通计划不符")
	}
	return nil
}
