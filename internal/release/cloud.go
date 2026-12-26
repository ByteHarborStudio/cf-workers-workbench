package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/webhuage-debug/cf-workers-workbench/internal/cfshape"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"
	"time"
)

const origin = "https://api.cloudflare.com/client/v4"
const healthCompatibilityDate = "2025-01-01"

var tokenPattern = regexp.MustCompile("^[A-Za-z0-9_-]{20,256}$")
var subdomainPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// This adapter is an isolated existing-Worker contract candidate. It is not
// wired to desktop cloud writes until genuine authorization/evidence exists.
type CloudAdapter struct {
	scope Scope
	token string
	http  *http.Client
	base  string
}

func NewCloudAdapter(scope Scope, token string) (*CloudAdapter, error) {
	if !accountID.MatchString(scope.Account) || !isolatedName.MatchString(scope.Worker) || !tokenPattern.MatchString(token) {
		return nil, errors.New("invalid isolated cloud scope or token")
	}
	return &CloudAdapter{scope: scope, token: token, base: "/accounts/" + scope.Account + "/workers/scripts/" + scope.Worker, http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (a *CloudAdapter) request(ctx context.Context, method, path, contentType string, body io.Reader) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/accounts/"+a.scope.Account+"/") {
		return nil, errors.New("out-of-scope cloud route")
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+path, body)
	if err != nil {
		return nil, errors.New("invalid cloud request")
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, errors.New("cloud request failed; write outcome may be uncertain")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cloud request rejected (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return nil, errors.New("cloud response unreadable")
	}
	var result struct {
		Success bool
		Result  json.RawMessage
	}
	if json.Unmarshal(data, &result) != nil || !result.Success || len(result.Result) == 0 {
		return nil, errors.New("cloud response not confirmed")
	}
	return result.Result, nil
}
func (a *CloudAdapter) Current(ctx context.Context) (Deployment, error) {
	b, err := a.request(ctx, "GET", a.base+"/deployments", "", nil)
	if err != nil {
		return Deployment{}, err
	}
	type rawDeployment struct {
		ID       string
		Versions []struct {
			ID         string `json:"version_id"`
			Percentage *float64
		}
	}
	rows, err := cfshape.List[rawDeployment](b, "deployments")
	if err != nil || len(rows) == 0 {
		return Deployment{}, errors.New("existing deployment required")
	}
	d := rows[0]
	if !uuid.MatchString(d.ID) || len(d.Versions) != 1 || d.Versions[0].Percentage == nil || *d.Versions[0].Percentage != 100 || !uuid.MatchString(d.Versions[0].ID) {
		return Deployment{}, errors.New("unknown or split deployment")
	}
	return Deployment{ID: d.ID, Version: d.Versions[0].ID}, nil
}
func (a *CloudAdapter) baseline(ctx context.Context, g Gate) error {
	e := g.Evidence
	if g.Scope != a.scope || e.Scope != a.scope || !e.WriteVerified || !e.CostConfirmed || !e.Isolated || !e.Expires.After(time.Now()) || !uuid.MatchString(g.Base) || !uuid.MatchString(g.BaseVersion) {
		return errors.New("unverified write gate")
	}
	d, err := a.Current(ctx)
	if err != nil || d.ID != g.Base || d.Version != g.BaseVersion {
		return errors.New("deployment baseline changed")
	}
	return nil
}
func (a *CloudAdapter) Upload(ctx context.Context, g Gate, marker string) (Version, error) {
	if !uuid.MatchString(marker) {
		return Version{}, errors.New("invalid version marker")
	}
	if err := a.baseline(ctx, g); err != nil {
		return Version{}, err
	}
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	part := func(name, file, kind string, data []byte) error {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": file}))
		h.Set("Content-Type", kind)
		p, e := m.CreatePart(h)
		if e != nil {
			return e
		}
		_, e = p.Write(data)
		return e
	}
	meta, _ := json.Marshal(map[string]any{"main_module": "worker.js", "compatibility_date": healthCompatibilityDate, "annotations": map[string]string{"workers/tag": "r04-" + marker}})
	output, _ := json.Marshal(map[string]any{"ok": true, "marker": marker})
	source := []byte("export default {async fetch(r){return new URL(r.url).pathname==='/health'?Response.json(" + string(output) + "):new Response('Not found',{status:404});}}")
	if err := part("metadata", "metadata.json", "application/json", meta); err != nil {
		return Version{}, err
	}
	if err := part("worker.js", "worker.js", "application/javascript+module", source); err != nil {
		return Version{}, err
	}
	if err := m.Close(); err != nil {
		return Version{}, err
	}
	b, err := a.request(ctx, "POST", a.base+"/versions?bindings_inherit=strict", m.FormDataContentType(), &buf)
	if err != nil {
		return Version{}, err
	}
	var r struct{ ID string }
	if json.Unmarshal(b, &r) != nil || !uuid.MatchString(r.ID) {
		return Version{}, errors.New("upload acknowledgement invalid")
	}
	return Version{ID: r.ID, Marker: marker}, nil
}
func (a *CloudAdapter) Activate(ctx context.Context, g Gate, version string) (Deployment, error) {
	if !uuid.MatchString(version) {
		return Deployment{}, errors.New("invalid version")
	}
	if err := a.baseline(ctx, g); err != nil {
		return Deployment{}, err
	}
	body, _ := json.Marshal(map[string]any{"strategy": "percentage", "versions": []map[string]any{{"version_id": version, "percentage": 100}}})
	b, err := a.request(ctx, "POST", a.base+"/deployments", "application/json", bytes.NewReader(body))
	if err != nil {
		return Deployment{}, err
	}
	var r struct{ ID string }
	if json.Unmarshal(b, &r) != nil || !uuid.MatchString(r.ID) {
		return Deployment{}, errors.New("activation acknowledgement invalid")
	}
	return Deployment{ID: r.ID, Version: version}, nil
}
func (a *CloudAdapter) FindVersion(ctx context.Context, marker string) (*Version, error) {
	if !uuid.MatchString(marker) {
		return nil, errors.New("invalid marker")
	}
	b, err := a.request(ctx, "GET", a.base+"/versions?page=1&per_page=25", "", nil)
	if err != nil {
		return nil, err
	}
	type rawVersion struct {
		ID          string
		Annotations map[string]string
		Metadata    struct{ Annotations map[string]string }
	}
	rows, err := cfshape.List[rawVersion](b, "items")
	if err != nil {
		return nil, errors.New("version listing unconfirmed")
	}
	var found *Version
	for _, v := range rows {
		tag := v.Annotations["workers/tag"]
		if tag == "" {
			tag = v.Metadata.Annotations["workers/tag"]
		}
		if uuid.MatchString(v.ID) && tag == "r04-"+marker {
			if found != nil {
				return nil, errors.New("ambiguous version marker")
			}
			found = &Version{ID: v.ID, Marker: marker}
		}
	}
	return found, nil
}
func (a *CloudAdapter) Verify(ctx context.Context, marker string) (Health, error) {
	if !uuid.MatchString(marker) {
		return Health{}, errors.New("invalid marker")
	}
	b, err := a.request(ctx, "GET", "/accounts/"+a.scope.Account+"/workers/subdomain", "", nil)
	if err != nil {
		return Health{}, err
	}
	var r struct{ Subdomain string }
	if json.Unmarshal(b, &r) != nil || !subdomainPattern.MatchString(r.Subdomain) {
		return Health{}, errors.New("workers.dev subdomain unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+a.scope.Worker+"."+r.Subdomain+".workers.dev/health?check="+marker, nil)
	if err != nil {
		return Health{}, err
	}
	req.Header.Set("Cache-Control", "no-store")
	resp, err := a.http.Do(req)
	if err != nil {
		return Health{}, errors.New("health request failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 {
		return Health{}, errors.New("health response unreadable")
	}
	var h struct {
		OK     bool
		Marker string
	}
	return Health{Status: resp.StatusCode, Matched: json.Unmarshal(data, &h) == nil && h.OK && h.Marker == marker}, nil
}
