package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"
)

const pagesBranch = "main"
const pagesCompatibilityDate = "2025-01-01"

var pagesName = regexp.MustCompile(`^workbench-pages-[a-f0-9]{12}$`)
var pagesMarker = regexp.MustCompile(`^workbench-pages-[a-f0-9]{24}$`)

type PagesDeployment struct {
	ID          string `json:"id"`
	Environment string `json:"environment"`
	LatestStage struct {
		Status string `json:"status"`
	} `json:"latest_stage"`
	Trigger struct {
		Metadata struct {
			CommitMessage string `json:"commit_message"`
		} `json:"metadata"`
	} `json:"deployment_trigger"`
}

type PagesProject struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	Subdomain         string          `json:"subdomain"`
	Branch            string          `json:"production_branch"`
	Latest            PagesDeployment `json:"latest_deployment"`
	Canonical         PagesDeployment `json:"canonical_deployment"`
	CreatedOn         string          `json:"created_on"`
	Domains           []string        `json:"domains"`
	Source            json.RawMessage `json:"source"`
	DeploymentConfigs struct {
		Production pagesDeploymentConfig `json:"production"`
		Preview    pagesDeploymentConfig `json:"preview"`
	} `json:"deployment_configs"`
}

type pagesDeploymentConfig struct {
	Services map[string]struct {
		Service string `json:"service"`
	} `json:"services"`
}

func (c *Cloud) pagesBase() string { return "/accounts/" + c.account + "/pages/projects" }

func IsWorkbenchPagesProject(name string) bool { return pagesName.MatchString(name) }

func (c *Cloud) CheckPages(ctx context.Context) error {
	_, err := c.request(ctx, http.MethodGet, c.pagesBase()+"?per_page=1", "", nil, false)
	return err
}

func (c *Cloud) PagesProject(ctx context.Context, name string) (PagesProject, error) {
	if !IsWorkbenchPagesProject(name) {
		return PagesProject{}, errors.New("需要工作台生成的隔离 Pages 项目名称")
	}
	out, err := c.request(ctx, http.MethodGet, c.pagesBase()+"/"+name, "", nil, false)
	if err != nil {
		return PagesProject{}, err
	}
	return decodePagesProject(out, name)
}

func PagesProjectMissing(err error) bool {
	var failure *cloudHTTPError
	return errors.As(err, &failure) && failure.status == http.StatusNotFound
}

func (c *Cloud) CreatePagesProject(ctx context.Context, name string) (PagesProject, error) {
	if !IsWorkbenchPagesProject(name) {
		return PagesProject{}, errors.New("需要工作台生成的隔离 Pages 项目名称")
	}
	body, _ := json.Marshal(map[string]string{"name": name, "production_branch": pagesBranch})
	out, err := c.request(ctx, http.MethodPost, c.pagesBase(), "application/json", bytes.NewReader(body), false)
	if err != nil {
		return PagesProject{}, err
	}
	return decodePagesProject(out, name)
}

func decodePagesProject(out envelope, name string) (PagesProject, error) {
	var project PagesProject
	if json.Unmarshal(out.Result, &project) != nil || project.ID == "" ||
		project.Name != name || project.Subdomain != name+".pages.dev" || project.Branch != pagesBranch {
		return PagesProject{}, errors.New("Cloudflare 未确认隔离 Pages 项目及默认域名")
	}
	return project, nil
}

func (c *Cloud) DeployPages(ctx context.Context, name, marker, source string) (PagesDeployment, error) {
	return c.deployPages(ctx, name, marker, source, "")
}

func (c *Cloud) deployPages(ctx context.Context, name, marker, source, service string) (PagesDeployment, error) {
	if !IsWorkbenchPagesProject(name) || !pagesMarker.MatchString(marker) || len(source) == 0 || len(source) > 512<<10 {
		return PagesDeployment{}, errors.New("Pages 部署计划无效")
	}
	body, kind, err := packagePages(marker, source, service)
	if err != nil {
		return PagesDeployment{}, err
	}
	out, err := c.request(ctx, http.MethodPost, c.pagesBase()+"/"+name+"/deployments", kind, body, false)
	if err != nil {
		return PagesDeployment{}, err
	}
	var deployment PagesDeployment
	if json.Unmarshal(out.Result, &deployment) != nil || deployment.ID == "" || deployment.Environment != "production" {
		return PagesDeployment{}, errors.New("Cloudflare 未确认 Pages 生产部署")
	}
	return deployment, nil
}

// Pages advanced mode uses a Module Worker bundle. All paths are served by
// that module, so the static asset manifest has no entries.
func pagesUpload(marker, source string) (io.Reader, string, error) {
	return packagePages(marker, source, "")
}

func packagePages(marker, source, service string) (io.Reader, string, error) {
	var inner bytes.Buffer
	bundle := multipart.NewWriter(&inner)
	bindings := []map[string]string{}
	if service != "" {
		bindings = append(bindings, map[string]string{
			"type": "service", "name": SubscriptionServiceBinding, "service": service, "environment": "production",
		})
	}
	metadata, _ := json.Marshal(map[string]any{
		"main_module": "_worker.js", "compatibility_date": pagesCompatibilityDate, "bindings": bindings,
	})
	if err := bundle.WriteField("metadata", string(metadata)); err != nil {
		return nil, "", err
	}
	if err := pagesFile(bundle, "_worker.js", "application/javascript+module", strings.NewReader(source)); err != nil {
		return nil, "", err
	}
	if err := bundle.Close(); err != nil {
		return nil, "", err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, field := range [][2]string{{"manifest", "{}"}, {"branch", pagesBranch}, {"commit_message", marker}} {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return nil, "", err
		}
	}
	if err := pagesFile(form, "_worker.bundle", bundle.FormDataContentType(), &inner); err != nil {
		return nil, "", err
	}
	const routes = `{"version":1,"include":["/*"],"exclude":[]}`
	if err := pagesFile(form, "_routes.json", "application/json", strings.NewReader(routes)); err != nil {
		return nil, "", err
	}
	if err := form.Close(); err != nil {
		return nil, "", err
	}
	return &body, form.FormDataContentType(), nil
}

func pagesFile(form *multipart.Writer, name, mediaType string, data io.Reader) error {
	headers := textproto.MIMEHeader{}
	headers.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": name}))
	headers.Set("Content-Type", mediaType)
	part, err := form.CreatePart(headers)
	if err != nil {
		return err
	}
	_, err = io.Copy(part, data)
	return err
}
