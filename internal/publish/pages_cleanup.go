package publish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
)

// DemoPagesTarget identifies the exact project revision reviewed by the user.
type DemoPagesTarget struct {
	Name       string `json:"name"`
	ProjectID  string `json:"project_id"`
	Deployment string `json:"deployment"`
	Subdomain  string `json:"subdomain"`
	CreatedOn  string `json:"created_on"`
}

func (p PagesProject) demoTarget() (DemoPagesTarget, bool) {
	canonical := p.Canonical
	marker := canonical.Trigger.Metadata.CommitMessage
	if !IsWorkbenchPagesProject(p.Name) || p.ID == "" || p.Subdomain != p.Name+".pages.dev" ||
		p.Branch != pagesBranch || (len(p.Source) > 0 && string(p.Source) != "null") ||
		len(p.DeploymentConfigs.Production.Services) != 0 || len(p.DeploymentConfigs.Preview.Services) != 0 ||
		canonical.ID == "" || canonical.ID != p.Latest.ID || canonical.Environment != "production" ||
		canonical.LatestStage.Status != "success" || !pagesMarker.MatchString(marker) ||
		p.Latest.Trigger.Metadata.CommitMessage != marker {
		return DemoPagesTarget{}, false
	}
	for _, domain := range p.Domains {
		if domain != p.Subdomain {
			return DemoPagesTarget{}, false
		}
	}
	return DemoPagesTarget{
		Name: p.Name, ProjectID: p.ID, Deployment: canonical.ID, Subdomain: p.Subdomain, CreatedOn: p.CreatedOn,
	}, true
}

func (c *Cloud) ListDemoPagesTargets(ctx context.Context) ([]DemoPagesTarget, error) {
	const pageSize = 10
	targets := []DemoPagesTarget{}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		path := fmt.Sprintf("%s?page=%d&per_page=%d", c.pagesBase(), page, pageSize)
		out, err := c.request(ctx, http.MethodGet, path, "", nil, false)
		if err != nil {
			return nil, err
		}
		var projects []PagesProject
		if err := json.Unmarshal(out.Result, &projects); err != nil || projects == nil {
			return nil, errors.New("Cloudflare 返回的 Pages 项目列表无效")
		}
		for _, project := range projects {
			if target, ok := project.demoTarget(); ok && !seen[target.ProjectID] {
				targets = append(targets, target)
				seen[target.ProjectID] = true
			}
		}
		switch {
		case len(projects) == 0:
		case out.ResultInfo.TotalPages != nil && page >= *out.ResultInfo.TotalPages:
		case out.ResultInfo.TotalPages == nil && len(projects) < pageSize:
		default:
			continue
		}
		sort.SliceStable(targets, func(i, j int) bool { return targets[i].CreatedOn > targets[j].CreatedOn })
		return targets, nil
	}
}

func (c *Cloud) DeleteDemoPagesTarget(ctx context.Context, expected DemoPagesTarget) error {
	project, err := c.PagesProject(ctx, expected.Name)
	if PagesProjectMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	target, ok := project.demoTarget()
	if !ok || target.ProjectID != expected.ProjectID || target.Deployment != expected.Deployment {
		return errors.New("项目或部署已变化，请刷新清理列表并重新核对")
	}
	path := c.pagesBase() + "/" + project.Name
	domains, err := c.request(ctx, http.MethodGet, path+"/domains", "", nil, false)
	if err != nil {
		return err
	}
	var customDomains []json.RawMessage
	if json.Unmarshal(domains.Result, &customDomains) != nil || customDomains == nil || len(customDomains) != 0 {
		return errors.New("无法确认项目没有自定义域名，请在 Cloudflare 控制台核对")
	}
	deploys, err := c.request(ctx, http.MethodGet, path+"/deployments?per_page=2", "", nil, false)
	if err != nil {
		return err
	}
	var deployments []PagesDeployment
	if json.Unmarshal(deploys.Result, &deployments) != nil || len(deployments) != 1 ||
		deployments[0].ID != expected.Deployment ||
		deployments[0].Environment != "production" ||
		deployments[0].Trigger.Metadata.CommitMessage != project.Canonical.Trigger.Metadata.CommitMessage ||
		(deploys.ResultInfo.TotalCount != nil && *deploys.ResultInfo.TotalCount != 1) ||
		(deploys.ResultInfo.TotalPages != nil && *deploys.ResultInfo.TotalPages > 1) {
		return errors.New("项目包含其他部署或历史不完整，请在 Cloudflare 控制台核对")
	}
	current, err := c.PagesProject(ctx, expected.Name)
	if PagesProjectMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	currentTarget, ok := current.demoTarget()
	if !ok || currentTarget != target {
		return errors.New("项目或部署已变化，请刷新清理列表并重新核对")
	}
	_, deleteErr := c.request(ctx, http.MethodDelete, path, "", nil, false)
	_, checkErr := c.PagesProject(ctx, expected.Name)
	if PagesProjectMissing(checkErr) {
		return nil
	}
	if deleteErr != nil {
		return fmt.Errorf("尚未确认项目已删除，请刷新列表核对：%w", deleteErr)
	}
	return errors.New("Cloudflare 尚未确认项目已移除，请刷新列表核对")
}
