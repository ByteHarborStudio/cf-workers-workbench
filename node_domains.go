package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

type nodeDomainPlan struct {
	token, account, draft, deployment, version string
	check                                      publish.DomainCheck
	expires                                    time.Time
	session                                    context.Context
}

type NodeDomainPreview struct {
	publish.DomainCheck
	Plan string `json:"plan,omitempty"`
}

func (a *App) InspectNodeDomain(id string, rev int64, target publish.DomainTarget) (NodeDomainPreview, error) {
	done, err := a.begin()
	if err != nil {
		return NodeDomainPreview{}, err
	}
	defer done()
	a.domainPlan = nil
	ctx, cloud, state, err := a.domainSession(id, rev)
	if err != nil {
		return NodeDomainPreview{}, err
	}
	check, err := cloud.InspectDomain(ctx, target, state.Worker)
	if err != nil {
		return NodeDomainPreview{}, err
	}
	view := NodeDomainPreview{DomainCheck: check}
	if check.Status == "available" {
		token, err := uuid.NewRandom()
		if err != nil {
			return NodeDomainPreview{}, err
		}
		view.Plan = token.String()
		a.domainPlan = &nodeDomainPlan{
			token: view.Plan, account: state.Account, draft: id, deployment: state.ActiveDeployment,
			version: state.ActiveVersion, check: check, expires: time.Now().Add(5 * time.Minute), session: ctx,
		}
	}
	return view, nil
}

func (a *App) BindNodeDomain(id string, rev int64, token string, confirmed bool) (publish.DomainCheck, error) {
	done, err := a.begin()
	if err != nil {
		return publish.DomainCheck{}, err
	}
	defer done()
	plan := a.domainPlan
	if !confirmed || plan == nil || token != plan.token || id != plan.draft || plan.session.Err() != nil ||
		time.Now().After(plan.expires) {
		return publish.DomainCheck{}, errors.New("请重新预检并确认绑定")
	}
	a.domainPlan = nil
	ctx, cloud, state, err := a.domainSession(id, rev)
	if err != nil {
		return publish.DomainCheck{}, err
	}
	if state.Account != plan.account || state.ActiveDeployment != plan.deployment || state.ActiveVersion != plan.version {
		return publish.DomainCheck{}, errors.New("账户或部署已改变，请重新预检")
	}
	current, err := cloud.InspectDomain(ctx, plan.check.DomainTarget, state.Worker)
	if err != nil {
		return publish.DomainCheck{}, err
	}
	if current == plan.check {
		return cloud.AttachDomain(ctx, current)
	}
	if current.Status == "bound" && current.ZoneID == plan.check.ZoneID && current.Worker == plan.check.Worker {
		return current, nil
	}
	return publish.DomainCheck{}, errors.New("子域名或 DNS 记录已变化，请重新预检")
}

func (a *App) ProbeNodeDomain(id string, rev int64, target publish.DomainTarget) (workbench.ConnectionCheck, error) {
	done, err := a.begin()
	if err != nil {
		return workbench.ConnectionCheck{}, err
	}
	defer done()
	ctx, endpoint, err := a.confirmedDomainEndpoint(id, rev, target)
	if err != nil {
		return workbench.ConnectionCheck{}, err
	}
	return workbench.CheckPublicHTTPS(ctx, endpoint), nil
}

func (a *App) DiagnoseDomainLines(id string, rev int64, target publish.DomainTarget) (linecheck.Report, error) {
	done, err := a.begin()
	if err != nil {
		return linecheck.Report{}, err
	}
	defer done()
	ctx, endpoint, err := a.confirmedDomainEndpoint(id, rev, target)
	if err != nil {
		return linecheck.Report{}, err
	}
	return linecheck.CheckVerifiedEndpoint(ctx, endpoint)
}

func (a *App) ExportDomainNodeLink(id string, rev int64, key, protocol string, target publish.DomainTarget) (string, error) {
	if protocol != "vless" && protocol != "trojan" {
		return "", errors.New("不支持的节点链接类型")
	}
	done, err := a.begin()
	if err != nil {
		return "", err
	}
	defer done()
	return a.nodeConfiguration(id, rev, key, protocol, &target)
}

func (a *App) SaveDomainNodeConfig(id string, rev int64, key, format string, target publish.DomainTarget) (bool, error) {
	switch format {
	case "mihomo":
		return a.saveNodeConfig(id, rev, key, format, runtime.SaveDialogOptions{
			Title: "保存 Clash Meta / Mihomo 配置", DefaultFilename: "workers-domain.yaml",
			Filters: []runtime.FileFilter{{DisplayName: "YAML", Pattern: "*.yaml;*.yml"}},
		}, &target)
	case "sing-box-vless", "sing-box-trojan":
		return a.saveNodeConfig(id, rev, key, format, runtime.SaveDialogOptions{
			Title: "保存 sing-box 配置", DefaultFilename: "workers-domain-" + strings.TrimPrefix(format, "sing-box-") + ".json",
			Filters: []runtime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
		}, &target)
	default:
		return false, errors.New("不支持的客户端配置")
	}
}

func (a *App) domainSession(id string, rev int64) (context.Context, *publish.Cloud, publish.State, error) {
	artifact, err := a.artifact(id, rev)
	if err != nil {
		return nil, nil, publish.State{}, err
	}
	if !strings.HasPrefix(artifact.Source, nodeprofile.SourcePrefix) {
		return nil, nil, publish.State{}, errors.New("请打开工作台创建的节点草稿")
	}
	ctx, controller, err := a.publishSession()
	if err != nil {
		return nil, nil, publish.State{}, err
	}
	cloud, ok := controller.API.(*publish.Cloud)
	if !ok {
		return nil, nil, publish.State{}, errors.New("当前账户无法操作自定义域名")
	}
	state, err := controller.VerifiedArtifact(ctx, artifact)
	return ctx, cloud, state, err
}

func (a *App) confirmedDomainEndpoint(id string, rev int64, target publish.DomainTarget) (context.Context, string, error) {
	ctx, cloud, state, err := a.domainSession(id, rev)
	if err != nil {
		return nil, "", err
	}
	check, err := cloud.InspectDomain(ctx, target, state.Worker)
	if err != nil {
		return nil, "", err
	}
	if check.Status != "bound" {
		return nil, "", errors.New("此域名尚未绑定到当前节点 Worker")
	}
	return ctx, check.URL, nil
}
