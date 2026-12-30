package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/cfshape"
)

const origin = "https://api.cloudflare.com/client/v4"

var tokenRE = regexp.MustCompile("^[A-Za-z0-9_-]{20,256}$")
var subdomainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

type Cloud struct {
	account, token string
	http           *http.Client
	onAuthError    func(error)
}

func NewCloud(account, token string, onAuthError func(error)) (*Cloud, error) {
	if !accountRE.MatchString(account) || !tokenRE.MatchString(token) {
		return nil, errors.New("invalid authorized account or token")
	}
	return &Cloud{account: account, token: token, onAuthError: onAuthError, http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type envelope struct {
	Success    bool
	Result     json.RawMessage
	Errors     []struct{ Code int }
	ResultInfo struct {
		TotalPages *int `json:"total_pages"`
		TotalCount *int `json:"total_count"`
	} `json:"result_info"`
}

type cloudHTTPError struct{ status, code int }

func (e *cloudHTTPError) Error() string {
	if e.code > 0 {
		return fmt.Sprintf("Cloudflare 拒绝请求（HTTP %d，错误代码 %d）", e.status, e.code)
	}
	return fmt.Sprintf("Cloudflare 拒绝请求（HTTP %d）", e.status)
}

func (c *Cloud) request(ctx context.Context, method, path, contentType string, body io.Reader, createOnly bool) (envelope, error) {
	var out envelope
	req, e := http.NewRequestWithContext(ctx, method, origin+path, body)
	if e != nil {
		return out, errors.New("invalid Cloudflare request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if createOnly {
		req.Header.Set("If-None-Match", "*")
	}
	r, e := c.http.Do(req)
	if e != nil {
		return out, errors.New("Cloudflare 网络请求失败；写入结果须核对")
	}
	defer r.Body.Close()
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		failure := &cloudHTTPError{status: r.StatusCode}
		var response envelope
		if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&response) == nil && len(response.Errors) > 0 {
			failure.code = response.Errors[0].Code
		}
		if r.StatusCode == http.StatusUnauthorized && c.onAuthError != nil {
			c.onAuthError(cfshape.ErrUnauthorized)
		}
		return out, failure
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, (8<<20)+1))
	if e != nil || len(b) > 8<<20 {
		return out, errors.New("Cloudflare 响应无效")
	}
	if json.Unmarshal(b, &out) != nil || !out.Success || len(out.Result) == 0 {
		return out, errors.New("Cloudflare 未确认成功")
	}
	return out, nil
}
func (c *Cloud) base(name string) (string, error) {
	if !workerRE.MatchString(name) {
		return "", errors.New("not a generated isolated Worker")
	}
	return "/accounts/" + c.account + "/workers/scripts/" + name, nil
}

func (c *Cloud) workerBase(name string) (string, error) {
	if !workerRE.MatchString(name) {
		return "", errors.New("not a generated isolated Worker")
	}
	return "/accounts/" + c.account + "/workers/workers/" + name, nil
}

func (c *Cloud) Endpoint(ctx context.Context, name string) (Endpoint, error) {
	path, err := c.workerBase(name)
	if err != nil {
		return Endpoint{}, err
	}
	response, err := c.request(ctx, "GET", path, "", nil, false)
	if err != nil {
		return Endpoint{}, err
	}
	var worker struct {
		Name      string
		Subdomain Endpoint
	}
	if json.Unmarshal(response.Result, &worker) != nil || worker.Name != name {
		return Endpoint{}, errors.New("Worker 地址响应与隔离资源不匹配")
	}
	if worker.Subdomain.URL == "" {
		return Endpoint{}, nil
	}
	address, err := url.Parse(worker.Subdomain.URL)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Host != address.Hostname() ||
		(address.Path != "" && address.Path != "/") || address.RawQuery != "" || address.ForceQuery || address.Fragment != "" {
		return Endpoint{}, errors.New("Worker 地址格式无效")
	}
	labels := strings.Split(address.Hostname(), ".")
	if len(labels) != 4 || labels[0] != name || !subdomainLabel.MatchString(labels[1]) || labels[2] != "workers" || labels[3] != "dev" {
		return Endpoint{}, errors.New("Worker 地址与预期的 workers.dev 域名不匹配")
	}
	return worker.Subdomain, nil
}

func (c *Cloud) EnableWorkersDev(ctx context.Context, name string) error {
	path, err := c.workerBase(name)
	if err != nil {
		return err
	}
	body := strings.NewReader(`{"subdomain":{"enabled":true}}`)
	_, err = c.request(ctx, http.MethodPatch, path, "application/json", body, false)
	return err
}
func (c *Cloud) Verify(ctx context.Context) error {
	b, e := c.request(ctx, "GET", "/user/tokens/verify", "", nil, false)
	if e != nil {
		return e
	}
	var v struct{ Status string }
	if json.Unmarshal(b.Result, &v) != nil || v.Status == "" {
		return errors.New("无法核对 API Token 状态")
	}
	if v.Status != "active" {
		if c.onAuthError != nil {
			c.onAuthError(cfshape.ErrTokenInactive)
		}
		return cfshape.ErrTokenInactive
	}
	return nil
}
func (c *Cloud) Exists(ctx context.Context, name string) (bool, error) {
	if _, e := c.base(name); e != nil {
		return false, e
	}
	return c.scriptExists(ctx, name)
}

func (c *Cloud) scriptExists(ctx context.Context, name string) (bool, error) {
	b, e := c.request(ctx, "GET", "/accounts/"+c.account+"/workers/scripts", "", nil, false)
	if e != nil {
		return false, e
	}
	rows, e := cfshape.List[struct{ ID string }](b.Result, "")
	if e != nil {
		return false, e
	}
	if b.ResultInfo.TotalPages != nil && *b.ResultInfo.TotalPages > 1 || b.ResultInfo.TotalCount != nil && *b.ResultInfo.TotalCount != len(rows) {
		return false, errors.New("Worker 列表不完整")
	}
	seen := map[string]bool{}
	for _, v := range rows {
		if v.ID == "" || seen[v.ID] {
			return false, errors.New("Worker 列表不确定")
		}
		seen[v.ID] = true
	}
	return seen[name], nil
}
func (c *Cloud) Current(ctx context.Context, name string) (Active, error) {
	path, e := c.base(name)
	if e != nil {
		return Active{}, e
	}
	b, e := c.request(ctx, "GET", path+"/deployments", "", nil, false)
	if e != nil {
		return Active{}, e
	}
	type dep struct {
		ID       string
		Versions []struct {
			ID         string `json:"version_id"`
			Percentage *float64
		}
	}
	rows, e := cfshape.List[dep](b.Result, "deployments")
	if e != nil || len(rows) == 0 {
		return Active{}, errors.New("活动部署未知")
	}
	d := rows[0]
	if !uuidRE.MatchString(d.ID) || len(d.Versions) != 1 || d.Versions[0].Percentage == nil || *d.Versions[0].Percentage != 100 || !uuidRE.MatchString(d.Versions[0].ID) {
		return Active{}, errors.New("不支持未知或分流部署")
	}
	return Active{ID: d.ID, Version: d.Versions[0].ID}, nil
}

type rawVersion struct {
	ID          string
	Annotations map[string]string
	Metadata    struct{ Annotations map[string]string }
}

func tag(v rawVersion) string {
	a := v.Annotations["workers/tag"]
	b := v.Metadata.Annotations["workers/tag"]
	if a != "" && b != "" && a != b {
		return ""
	}
	if a != "" {
		return a
	}
	return b
}
func (c *Cloud) Version(ctx context.Context, name, id string) (RemoteVersion, error) {
	path, e := c.workerBase(name)
	if e != nil || !uuidRE.MatchString(id) {
		return RemoteVersion{}, errors.New("invalid version scope")
	}
	b, e := c.request(ctx, "GET", path+"/versions/"+id, "", nil, false)
	if e != nil {
		return RemoteVersion{}, e
	}
	var v rawVersion
	if json.Unmarshal(b.Result, &v) != nil || v.ID != id {
		return RemoteVersion{}, errors.New("版本详情无法核对")
	}
	return RemoteVersion{ID: id, Marker: tag(v)}, nil
}
func (c *Cloud) Find(ctx context.Context, name, marker string) (*RemoteVersion, error) {
	path, e := c.workerBase(name)
	if e != nil || !markerRE.MatchString(marker) {
		return nil, errors.New("invalid marker scope")
	}
	b, e := c.request(ctx, "GET", path+"/versions?page=1&per_page=25", "", nil, false)
	if e != nil {
		return nil, e
	}
	rows, e := cfshape.List[rawVersion](b.Result, "items")
	if e != nil {
		return nil, e
	}
	var found *RemoteVersion
	for _, v := range rows {
		if tag(v) == marker && uuidRE.MatchString(v.ID) {
			if found != nil {
				return nil, errors.New("版本标识不唯一")
			}
			found = &RemoteVersion{ID: v.ID, Marker: marker}
		}
	}
	return found, nil
}
func packageArtifact(a Artifact, marker string) ([]byte, string, error) {
	if e := a.validate(); e != nil {
		return nil, "", e
	}
	if !markerRE.MatchString(marker) {
		return nil, "", errors.New("invalid version marker")
	}
	return packageModules(map[string]any{
		"main_module": "worker.js", "compatibility_date": a.Date, "bindings": []any{},
		"annotations": map[string]string{"workers/tag": marker, "workers/message": "workbench sha256 " + a.Hash},
	}, workerModule{"worker.js", a.Source})
}

type workerModule struct{ name, source string }

func packageModules(metadata map[string]any, modules ...workerModule) ([]byte, string, error) {
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	part := func(name, file, kind string, data []byte) error {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": file}))
		h.Set("Content-Type", kind)
		w, e := m.CreatePart(h)
		if e != nil {
			return e
		}
		_, e = w.Write(data)
		return e
	}
	meta, err := json.Marshal(metadata)
	if err != nil {
		return nil, "", err
	}
	if e := part("metadata", "metadata.json", "application/json", meta); e != nil {
		return nil, "", e
	}
	for _, module := range modules {
		if err := part(module.name, module.name, "application/javascript+module", []byte(module.source)); err != nil {
			return nil, "", err
		}
	}
	if e := m.Close(); e != nil {
		return nil, "", e
	}
	return buf.Bytes(), m.FormDataContentType(), nil
}
func (c *Cloud) Create(ctx context.Context, name, marker string, a Artifact) error {
	path, e := c.base(name)
	if e != nil {
		return e
	}
	// This endpoint is create/update. Use a cryptographically random name and
	// immediately recheck the complete list; also send the standard conditional
	// header. Live enforcement of the header is not assumed or yet verified.
	exists, e := c.Exists(ctx, name)
	if e != nil {
		return e
	}
	if exists {
		return errors.New("目标已存在，拒绝覆盖")
	}
	data, ct, e := packageArtifact(a, marker)
	if e != nil {
		return e
	}
	b, e := c.request(ctx, "PUT", path, ct, bytes.NewReader(data), true)
	if e != nil {
		return e
	}
	var r struct{ ID string }
	if json.Unmarshal(b.Result, &r) != nil || r.ID != name {
		return errors.New("创建响应未匹配目标")
	}
	return nil
}
func (c *Cloud) Upload(ctx context.Context, name, marker string, a Artifact) (string, error) {
	path, e := c.base(name)
	if e != nil {
		return "", e
	}
	data, ct, e := packageArtifact(a, marker)
	if e != nil {
		return "", e
	}
	b, e := c.request(ctx, "POST", path+"/versions?bindings_inherit=strict", ct, bytes.NewReader(data), false)
	if e != nil {
		return "", e
	}
	var v struct{ ID string }
	if json.Unmarshal(b.Result, &v) != nil || !uuidRE.MatchString(v.ID) {
		return "", errors.New("版本上传结果未确认")
	}
	return v.ID, nil
}
func (c *Cloud) Activate(ctx context.Context, name, version string) (string, error) {
	path, e := c.base(name)
	if e != nil || !uuidRE.MatchString(version) {
		return "", errors.New("invalid activation target")
	}
	data, _ := json.Marshal(map[string]any{"strategy": "percentage", "versions": []map[string]any{{"version_id": version, "percentage": 100}}})
	b, e := c.request(ctx, "POST", path+"/deployments", "application/json", bytes.NewReader(data), false)
	if e != nil {
		return "", e
	}
	var v struct{ ID string }
	if json.Unmarshal(b.Result, &v) != nil || !uuidRE.MatchString(v.ID) {
		return "", errors.New("部署响应未确认")
	}
	return v.ID, nil
}
