package publish

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const cleanupProjectName = "workbench-pages-012345abcdef"

func cleanupFixture() PagesProject {
	project := PagesProject{
		ID: "project-id", Name: cleanupProjectName, Subdomain: cleanupProjectName + ".pages.dev",
		Branch: "main", Domains: []string{cleanupProjectName + ".pages.dev"},
	}
	project.Canonical.ID = "live-deploy"
	project.Canonical.Environment = "production"
	project.Canonical.LatestStage.Status = "success"
	project.Canonical.Trigger.Metadata.CommitMessage = "workbench-pages-0123456789abcdef01234567"
	project.Latest = project.Canonical
	return project
}

func cleanupResponse(status int, result any) (*http.Response, error) {
	body, err := json.Marshal(map[string]any{"success": status < 400, "result": result})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

func TestListDemoPagesTargetsExcludesSubscriptionAndCustomDomain(t *testing.T) {
	cloud, err := NewCloud(account, strings.Repeat("x", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	demo := cleanupFixture()
	withDomain := cleanupFixture()
	withDomain.ID = "with-domain"
	withDomain.Domains = append(withDomain.Domains, "example.org")
	service := cleanupFixture()
	service.ID = "subscription"
	service.DeploymentConfigs.Production.Services = map[string]struct {
		Service string `json:"service"`
	}{SubscriptionServiceBinding: {Service: "workbench-sub-example"}}
	cloud.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Query().Get("page") != "1" {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
		}
		return cleanupResponse(200, []PagesProject{withDomain, service, demo})
	})
	projects, err := cloud.ListDemoPagesTargets(ctx)
	if err != nil || len(projects) != 1 || projects[0].ProjectID != demo.ID {
		t.Fatalf("unexpected cleanup targets: %+v, %v", projects, err)
	}
}

func TestDeleteDemoPagesTargetChecksCloudState(t *testing.T) {
	for _, test := range []struct {
		name       string
		change     func(*PagesProject)
		domains    []string
		multiple   bool
		lostReply  bool
		wantDelete bool
	}{
		{name: "updated project", change: func(p *PagesProject) { p.ID = "replacement-id" }},
		{name: "attached domain", domains: []string{"example.org"}},
		{name: "multiple deployments", multiple: true},
		{name: "successful confirmation", wantDelete: true},
		{name: "lost reply after delete", lostReply: true, wantDelete: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud, err := NewCloud(account, strings.Repeat("x", 32), nil)
			if err != nil {
				t.Fatal(err)
			}
			project := cleanupFixture()
			expected, ok := project.demoTarget()
			if !ok {
				t.Fatal("test project must be eligible")
			}
			if test.change != nil {
				test.change(&project)
			}
			deleted := false
			cloud.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
				switch {
				case req.Method == http.MethodDelete:
					if deleted {
						t.Fatal("delete was sent twice")
					}
					deleted = true
					if test.lostReply {
						return nil, errors.New("reply lost")
					}
					return cleanupResponse(200, nil)
				case strings.HasSuffix(req.URL.Path, "/domains"):
					if len(test.domains) > 0 {
						return cleanupResponse(200, test.domains)
					}
					return cleanupResponse(200, []string{})
				case strings.HasSuffix(req.URL.Path, "/deployments"):
					deployments := []PagesDeployment{project.Canonical}
					if test.multiple {
						deployments = append(deployments, PagesDeployment{ID: "other"})
					}
					return cleanupResponse(200, deployments)
				case deleted:
					return cleanupResponse(404, nil)
				default:
					return cleanupResponse(200, project)
				}
			})
			err = cloud.DeleteDemoPagesTarget(ctx, expected)
			if deleted != test.wantDelete || (err == nil) != test.wantDelete {
				t.Fatalf("unexpected cleanup result: deleted=%t, err=%v", deleted, err)
			}
		})
	}
}
