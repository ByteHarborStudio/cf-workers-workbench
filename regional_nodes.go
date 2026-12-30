package main

import (
	"context"
	"errors"
	"strings"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
)

type regionalBatch struct {
	linecheck.RegionalReport
	Links []string `json:"links"`
}

type RegionalRequest struct {
	DraftID    string               `json:"draft_id"`
	Revision   int64                `json:"revision"`
	Credential string               `json:"credential"`
	Domain     publish.DomainTarget `json:"domain"`
}

func (a *App) BuildRegionalNodes(id string, rev int64, credential string, domain publish.DomainTarget, candidates string) (regionalBatch, error) {
	return a.BuildRegionalPool([]RegionalRequest{{DraftID: id, Revision: rev, Credential: credential, Domain: domain}}, candidates)
}

func (a *App) BuildRegionalPool(requests []RegionalRequest, candidates string) (regionalBatch, error) {
	done, err := a.begin()
	if err != nil {
		return regionalBatch{}, err
	}
	defer done()
	if len(requests) == 0 || len(requests) > linecheck.MaxRegionalSources {
		return regionalBatch{}, errors.New("请选择 1 至 3 个已部署的 Worker")
	}
	ctx, _, err := a.publishSession()
	if err != nil {
		return regionalBatch{}, err
	}
	var sources []linecheck.RegionalSource
	var unavailable []linecheck.RegionalSourceReport
	seen := make(map[string]bool, len(requests))
	byID := make(map[string]linecheck.RegionalSource, len(requests))
	for _, request := range requests {
		if request.DraftID == "" || seen[request.DraftID] {
			return regionalBatch{}, errors.New("同一 Worker 只能在批量检测中选择一次")
		}
		seen[request.DraftID] = true
		source, err := a.prepareRegionalSource(request)
		if err != nil {
			unavailable = append(unavailable, linecheck.RegionalSourceReport{
				ID: request.DraftID, Host: request.Domain.Hostname, Unavailable: err.Error(),
			})
			continue
		}
		sources = append(sources, source)
		byID[source.ID] = source
	}
	report := linecheck.RegionalReport{Routes: []linecheck.RegionalRoute{}, Sources: []linecheck.RegionalSourceReport{}}
	if len(sources) > 0 {
		report, err = linecheck.CheckRegionalPool(ctx, sources, candidates)
		if err != nil {
			return regionalBatch{}, err
		}
	}
	report.Sources = append(report.Sources, unavailable...)
	output := regionalBatch{RegionalReport: report, Links: make([]string, 0, len(report.Routes))}
	for _, route := range report.Routes {
		source := byID[route.Source]
		host := strings.TrimSuffix(strings.TrimPrefix(source.Endpoint, "https://"), "/")
		name := route.Colo + " · " + strings.ToUpper(route.Protocol) + " · " + route.IP
		if route.Backup {
			name += " · 备选"
		}
		node := nodeprofile.WSNode{
			Name:     name,
			Protocol: route.Protocol, Server: route.IP, Port: 443, Credential: source.Key.String(),
			SNI: host, Host: host, Path: route.Path(),
		}
		output.Links = append(output.Links, node.Link())
	}
	return output, nil
}

func (a *App) prepareRegionalSource(request RegionalRequest) (linecheck.RegionalSource, error) {
	artifact, err := a.artifact(request.DraftID, request.Revision)
	if err != nil {
		return linecheck.RegionalSource{}, err
	}
	key, err := nodeprofile.VerifyKey(request.Credential, artifact.Source)
	if err != nil {
		return linecheck.RegionalSource{}, err
	}
	_, endpoint, err := a.regionalEndpoint(artifact, request.Domain)
	if err != nil {
		return linecheck.RegionalSource{}, err
	}
	return linecheck.RegionalSource{ID: request.DraftID, Endpoint: endpoint, Key: key, NativeProbe: nodeprofile.HasNativeProbe(artifact.Source)}, nil
}

func (a *App) regionalEndpoint(artifact publish.Artifact, domain publish.DomainTarget) (context.Context, string, error) {
	if domain.Zone != "" || domain.Hostname != "" {
		return a.confirmedDomainEndpoint(artifact.ID, artifact.Revision, domain)
	}
	ctx, publisher, err := a.publishSession()
	if err != nil {
		return ctx, "", err
	}
	endpoint, err := publisher.PublishedEndpoint(ctx, artifact)
	return ctx, endpoint.URL, err
}
