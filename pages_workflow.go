package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

type pagesWorkflowView struct {
	Plan         string                    `json:"plan"`
	Project      string                    `json:"project"`
	Endpoint     string                    `json:"endpoint"`
	Stage        string                    `json:"stage"`
	Running      bool                      `json:"running"`
	Deployment   string                    `json:"deployment"`
	VerifiedAt   string                    `json:"verified_at"`
	Failure      string                    `json:"failure"`
	CanResume    bool                      `json:"can_resume"`
	Report       *linecheck.RegionalReport `json:"report,omitempty"`
	Subscription *subscription.State       `json:"subscription,omitempty"`
}

type pagesWorkflow struct {
	mu                     sync.Mutex
	scope                  context.Context
	key                    uuid.UUID
	source                 string
	createSent, deploySent bool
	projectID              string
	sub                    *subscription.Service
	view                   pagesWorkflowView
}

type pagesCloud interface {
	PagesProject(context.Context, string) (publish.PagesProject, error)
	CreatePagesProject(context.Context, string) (publish.PagesProject, error)
	DeployPages(context.Context, string, string, string) (publish.PagesDeployment, error)
}

func (a *App) pagesSession() (context.Context, *publish.Cloud, error) {
	ctx, _, cloud, err := a.service.PublishSession()
	return ctx, cloud, err
}

func (a *App) GetPagesWorkflow() pagesWorkflowView {
	ctx, _, err := a.pagesSession()
	if err != nil {
		return pagesWorkflowView{}
	}
	p := &a.pages
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.scope != ctx {
		return pagesWorkflowView{}
	}
	return p.view
}

func (a *App) PreparePagesWorkflow() (pagesWorkflowView, error) {
	done, err := a.begin()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	defer done()
	ctx, cloud, err := a.pagesSession()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	if err = cloud.CheckPages(ctx); err != nil {
		return pagesWorkflowView{}, fmt.Errorf("读取 Pages 项目失败，请核对账户权限：%w", err)
	}
	var nonce [18]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return pagesWorkflowView{}, errors.New("无法生成隔离 Pages 计划")
	}
	name := "workbench-pages-" + hex.EncodeToString(nonce[:6])
	if _, err := cloud.PagesProject(ctx, name); !publish.PagesProjectMissing(err) {
		if err != nil {
			return pagesWorkflowView{}, err
		}
		return pagesWorkflowView{}, errors.New("项目名称已存在，请重新生成计划")
	}
	credential, source, err := nodeprofile.New()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	p := &a.pages
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setScope(ctx)
	p.key, p.source = uuid.MustParse(credential), source
	p.createSent, p.deploySent, p.projectID = false, false, ""
	p.view.Plan = "workbench-pages-" + hex.EncodeToString(nonce[6:])
	p.view.Project, p.view.Endpoint = name, "https://"+name+".pages.dev"
	p.view.Stage, p.view.Deployment, p.view.Failure, p.view.CanResume = "planned", "", "", false
	p.view.Report = nil
	return p.view, nil
}

func (p *pagesWorkflow) setScope(ctx context.Context) {
	if p.scope == ctx {
		return
	}
	p.closeSubscription()
	p.scope = ctx
	p.view = pagesWorkflowView{}
}

func (p *pagesWorkflow) closeSubscription() {
	if p.sub != nil {
		p.sub.Close()
		p.sub = nil
	}
}

// ExecutePagesWorkflow never reissues an ambiguous creation or upload. A resume
// can find its deployment by the unique marker and continues the read-only check.
func (a *App) ExecutePagesWorkflow(plan string, confirmed bool) (pagesWorkflowView, error) {
	done, err := a.begin()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	defer done()
	scope, cloud, err := a.pagesSession()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	p := &a.pages
	if err := p.checkConfirmation(scope, plan, confirmed); err != nil {
		return pagesWorkflowView{}, err
	}
	p.setRunning()
	ctx, cancel := context.WithTimeout(scope, 3*time.Minute)
	defer cancel()
	err = p.deploy(ctx, cloud)
	if err == nil {
		err = p.verifyAndPublish(ctx)
	}
	return p.finish(err), nil
}

// A plan belongs to the current account session. deploy checks the destination
// again immediately before a write, even if the plan was reviewed earlier.
func (p *pagesWorkflow) checkConfirmation(scope context.Context, plan string, confirmed bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.scope != scope || scope.Err() != nil:
		return errors.New("账户授权已变化，请重新连接账户并生成部署计划")
	case plan == "" || plan != p.view.Plan:
		return errors.New("部署计划已变化，请核对当前计划后重新确认")
	case !confirmed:
		return errors.New("请勾选当前部署计划的确认框后再部署")
	default:
		return nil
	}
}

// RecheckPagesWorkflow reads a known Workbench Pages project in the authorized
// account and publishes only after the supplied node credential is verified.
func (a *App) RecheckPagesWorkflow(name, credential string) (pagesWorkflowView, error) {
	done, err := a.begin()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	defer done()
	scope, cloud, err := a.pagesSession()
	if err != nil {
		return pagesWorkflowView{}, err
	}
	key, err := uuid.Parse(strings.TrimSpace(credential))
	if err != nil || key.Version() != 4 || !publish.IsWorkbenchPagesProject(name) {
		return pagesWorkflowView{}, errors.New("请输入隔离 Pages 项目名称和节点 UUID")
	}
	project, err := cloud.PagesProject(scope, name)
	if err != nil {
		return pagesWorkflowView{}, err
	}
	if project.Canonical.ID == "" || project.Canonical.LatestStage.Status != "success" {
		return pagesWorkflowView{}, errors.New("Pages 生产部署尚未成功，请先核对项目状态")
	}
	p := &a.pages
	p.mu.Lock()
	p.setScope(scope)
	p.key, p.source, p.projectID = key, "", project.ID
	p.view.Plan, p.view.Project, p.view.Endpoint, p.view.Deployment = "", name, "https://"+project.Subdomain, project.Canonical.ID
	p.mu.Unlock()
	p.setRunning()
	ctx, cancel := context.WithTimeout(scope, 2*time.Minute)
	defer cancel()
	return p.finish(p.verifyAndPublish(ctx)), nil
}

func (a *App) PagesNodeUUID() (string, error) {
	scope, _, err := a.pagesSession()
	if err != nil {
		return "", err
	}
	p := &a.pages
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.scope != scope || p.key == uuid.Nil || p.view.Deployment == "" {
		return "", errors.New("当前没有可复制的 Pages 节点凭据")
	}
	return p.key.String(), nil
}

func (a *App) LoadVerifiedPagesDraft(version int) (string, error) {
	scope, _, err := a.pagesSession()
	if err != nil {
		return "", err
	}
	return a.pages.verifiedDraft(scope, version)
}

func (p *pagesWorkflow) verifiedDraft(scope context.Context, version int) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	verified := p.view.Subscription
	if p.scope != scope || p.view.Stage != "complete" || p.view.Running ||
		verified == nil || verified.Version != version || p.sub == nil {
		return "", errors.New("Pages 实测结果已变化，请重新读取验证结果")
	}
	return p.sub.Draft(version)
}

func (p *pagesWorkflow) setRunning() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.view.Running, p.view.Failure = true, ""
	p.view.Report = nil
}

func (p *pagesWorkflow) mark(stage string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.view.Stage = stage
}

func (p *pagesWorkflow) finish(err error) pagesWorkflowView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.view.Running = false
	p.view.CanResume = p.view.Plan != "" && p.createSent
	if err != nil {
		p.view.Failure = err.Error()
	}
	return p.view
}

func (p *pagesWorkflow) deploy(ctx context.Context, cloud pagesCloud) error {
	p.mark("create")
	project, err := cloud.PagesProject(ctx, p.view.Project)
	if !p.createSent {
		if !publish.PagesProjectMissing(err) {
			if err != nil {
				return err
			}
			return errors.New("目标项目已存在，已停止创建")
		}
		p.createSent = true
		project, err = cloud.CreatePagesProject(ctx, p.view.Project)
		if err == nil {
			p.projectID = project.ID
		}
	}
	if err != nil {
		return fmt.Errorf("Pages 项目状态待核对：%w", err)
	}
	if p.projectID != "" && project.ID != p.projectID {
		return errors.New("Pages 项目归属已变化，请重新核对")
	}
	// A matching random name is accepted after an uncertain create only when
	// it is still empty. Never upload over a different deployment.
	if p.projectID == "" && project.Latest.ID != "" {
		return errors.New("该 Pages 项目已有部署，无法认领本次创建结果")
	}
	p.projectID = project.ID
	p.mark("deploy")
	if !p.deploySent {
		if project.Latest.ID != "" {
			return errors.New("隔离项目已存在其他部署，已停止上传")
		}
		p.deploySent = true
		if _, err := cloud.DeployPages(ctx, project.Name, p.view.Plan, p.source); err != nil {
			return fmt.Errorf("Pages 上传结果待核对：%w", err)
		}
	}
	for attempt := 0; attempt < 12; attempt++ {
		current, err := cloud.PagesProject(ctx, project.Name)
		if err != nil {
			return err
		}
		if current.ID != p.projectID {
			return errors.New("Pages 项目归属已变化")
		}
		latest := current.Latest
		if latest.ID != "" && latest.Trigger.Metadata.CommitMessage != p.view.Plan {
			return errors.New("最新部署与本次计划不匹配")
		}
		if latest.LatestStage.Status == "failure" {
			return errors.New("Cloudflare Pages 部署失败，请查看项目部署日志")
		}
		if latest.ID != "" && latest.Environment == "production" && latest.LatestStage.Status == "success" && current.Canonical.ID == latest.ID {
			p.mu.Lock()
			p.view.Deployment = latest.ID
			p.mu.Unlock()
			return nil
		}
		if err := waitPages(ctx, 2*time.Second); err != nil {
			return err
		}
	}
	return errors.New("Pages 部署尚未核对为生效，可继续查询")
}

func (p *pagesWorkflow) verifyAndPublish(ctx context.Context) error {
	p.mark("verify")
	if err := checkPagesProbe(ctx, p.view.Endpoint, p.key); err != nil {
		return err
	}
	p.mark("measure")
	report, err := linecheck.CheckRegionalPool(ctx, []linecheck.RegionalSource{{
		ID: p.view.Project, Endpoint: p.view.Endpoint, Key: p.key, NativeProbe: true,
	}}, "")
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.view.Report = &report
	p.mu.Unlock()
	if len(report.Routes) == 0 {
		return errors.New("没有线路通过代理请求实测，订阅保留上次的结果")
	}
	p.mark("subscription")
	host := strings.TrimPrefix(p.view.Endpoint, "https://")
	var links strings.Builder
	for _, route := range report.Routes {
		name := route.Colo + " · " + strings.ToUpper(route.Protocol) + " · " + route.IP
		node := nodeprofile.WSNode{Name: name, Protocol: route.Protocol, Server: route.IP, Port: 443,
			Credential: p.key.String(), SNI: host, Host: host, Path: route.Path()}
		links.WriteString(node.Link())
		links.WriteByte('\n')
	}
	p.mu.Lock()
	if p.sub == nil {
		p.sub = &subscription.Service{}
	}
	sub := p.sub
	p.mu.Unlock()
	input := links.String()
	preview, err := sub.Inspect(input)
	if err != nil {
		return err
	}
	var published *subscription.State
	if preview.Changed {
		state, err := sub.Publish(input, preview.Digest)
		if err != nil {
			return err
		}
		published = &state
	}
	p.mu.Lock()
	if published != nil {
		p.view.Subscription = published
	}
	p.view.VerifiedAt = time.Now().Format(time.RFC3339)
	p.view.Stage = "complete"
	p.mu.Unlock()
	return nil
}

func checkPagesProbe(ctx context.Context, endpoint string, key uuid.UUID) error {
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	check := func(auth bool) (int, bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+nodeprofile.ProbePath, nil)
		if err != nil {
			return 0, false
		}
		if auth {
			req.Header.Set(nodeprofile.ProbeAuthHeader, key.String())
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, false
		}
		res.Body.Close()
		return res.StatusCode, res.Header.Get(nodeprofile.ProbeHeader) == nodeprofile.ProbeVersion
	}
	var anonymous, authorized int
	for attempt := 0; attempt < 4; attempt++ {
		anonymous, _ = check(false)
		var marker bool
		authorized, marker = check(true)
		if anonymous == http.StatusForbidden && authorized == http.StatusOK && marker {
			return nil
		}
		if anonymous == http.StatusForbidden && authorized == http.StatusForbidden {
			return errors.New("Pages 公网接口已响应，请核对节点 UUID")
		}
		if attempt < 3 {
			if err := waitPages(ctx, 2*time.Second); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("Pages 公网探针未通过，匿名 HTTP %d，授权 HTTP %d", anonymous, authorized)
}

func waitPages(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
