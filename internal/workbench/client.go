package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/webhuage-debug/cf-workers-workbench/internal/cfshape"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const apiOrigin = "https://api.cloudflare.com/client/v4"
const maxResponse = 8 << 20

var accountPattern = regexp.MustCompile(`^[A-Fa-f0-9]{32}$`)
var workerPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,55}[a-z0-9])?$`)
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,256}$`)

type Client struct{ http *http.Client }

func NewClient() *Client {
	return &Client{http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type envelope struct {
	Success    bool            `json:"success"`
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		TotalPages *int `json:"total_pages"`
		TotalCount *int `json:"total_count"`
	} `json:"result_info"`
}

func (c *Client) get(ctx context.Context, token, route string) (envelope, error) {
	var out envelope
	if !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") {
		return out, errors.New("API 路径无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiOrigin+route, nil)
	if err != nil {
		return out, errors.New("API 请求无效")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := c.http.Do(req)
	if err != nil {
		return out, errors.New("Cloudflare 连接失败或会话已取消")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return out, cfshape.ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("Cloudflare 请求失败（HTTP %d）", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(b) > maxResponse {
		return out, errors.New("API 响应读取失败或超出限制")
	}
	if json.Unmarshal(b, &out) != nil || !out.Success || len(out.Result) == 0 {
		return out, errors.New("Cloudflare 返回未确认成功的响应")
	}
	return out, nil
}
func decode[T any](raw json.RawMessage) (T, error) {
	var out T
	if json.Unmarshal(raw, &out) != nil {
		return out, errors.New("Cloudflare 数据结构不匹配")
	}
	return out, nil
}
func text(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func (c *Client) verify(ctx context.Context, token string) error {
	b, e := c.get(ctx, token, "/user/tokens/verify")
	if errors.Is(e, cfshape.ErrUnauthorized) {
		return cfshape.ErrTokenInactive
	}
	if e != nil {
		return e
	}
	v, e := decode[struct {
		Status string `json:"status"`
	}](b.Result)
	if e != nil || v.Status == "" {
		return errors.New("无法核对 API Token 状态")
	}
	if v.Status != "active" {
		return cfshape.ErrTokenInactive
	}
	return nil
}
func pages[T any](ctx context.Context, c *Client, token, route string) ([]T, bool, error) {
	items := make([]T, 0)
	for page := 1; page <= 5; page++ {
		b, e := c.get(ctx, token, fmt.Sprintf("%s?page=%d&per_page=50", route, page))
		if e != nil {
			return nil, false, e
		}
		list, e := decode[[]T](b.Result)
		if e != nil || list == nil {
			return nil, false, errors.New("列表接口返回结构不匹配")
		}
		items = append(items, list...)
		if b.ResultInfo.TotalPages != nil {
			if *b.ResultInfo.TotalPages < 0 {
				return nil, false, errors.New("分页数据无效")
			}
			if page >= *b.ResultInfo.TotalPages {
				return items, true, nil
			}
		} else if b.ResultInfo.TotalCount != nil {
			if *b.ResultInfo.TotalCount < 0 {
				return nil, false, errors.New("分页数据无效")
			}
			if len(items) >= *b.ResultInfo.TotalCount {
				return items, true, nil
			}
		} else if len(list) < 50 {
			return items, true, nil
		}
	}
	return items, false, nil
}
func (c *Client) accounts(ctx context.Context, token string) ([]Account, bool, error) {
	list, complete, e := pages[Account](ctx, c, token, "/accounts")
	if e != nil {
		return nil, false, e
	}
	out := make([]Account, 0, len(list))
	seen := map[string]bool{}
	for _, a := range list {
		if !accountPattern.MatchString(a.ID) || seen[a.ID] {
			complete = false
			continue
		}
		seen[a.ID] = true
		a.Name = text(a.Name, 200)
		if a.Name == "" {
			a.Name = "未命名账户"
		}
		out = append(out, a)
	}
	return out, complete, nil
}
func (c *Client) workers(ctx context.Context, token, account string) (WorkerList, error) {
	if !accountPattern.MatchString(account) {
		return WorkerList{}, errors.New("账户 ID 无效")
	}
	type rawWorker struct {
		ID       string `json:"id"`
		Modified string `json:"modified_on"`
	}
	// The official script-list API is a SinglePage result, unlike accounts/KV.
	// Sending unsupported pagination and replaying a full list can mark it
	// incomplete or create duplicates.
	b, e := c.get(ctx, token, "/accounts/"+account+"/workers/scripts")
	if e != nil {
		return WorkerList{}, e
	}
	list, e := cfshape.List[rawWorker](b.Result, "")
	if e != nil {
		return WorkerList{}, errors.New("Worker 列表结构不匹配")
	}
	complete := true
	if b.ResultInfo.TotalPages != nil && (*b.ResultInfo.TotalPages > 1 || *b.ResultInfo.TotalPages < 0) {
		complete = false
	}
	if b.ResultInfo.TotalCount != nil && *b.ResultInfo.TotalCount != len(list) {
		complete = false
	}
	items := make([]Worker, 0, len(list))
	seen := map[string]bool{}
	for _, v := range list {
		if !workerPattern.MatchString(v.ID) || seen[v.ID] {
			complete = false
			continue
		}
		seen[v.ID] = true
		items = append(items, Worker{Name: v.ID, Modified: text(v.Modified, 100)})
	}
	return WorkerList{Items: items, Complete: complete}, nil
}
func (c *Client) versions(ctx context.Context, token, account, name string) ([]Version, error) {
	if !accountPattern.MatchString(account) || !workerPattern.MatchString(name) {
		return nil, errors.New("资源名称或账户无效")
	}
	b, e := c.get(ctx, token, "/accounts/"+account+"/workers/scripts/"+name+"/versions?page=1&per_page=25")
	if e != nil {
		return nil, e
	}
	type raw struct {
		ID       string `json:"id"`
		Metadata struct {
			Created string `json:"created_on"`
			Source  string `json:"source"`
		} `json:"metadata"`
	}
	var rows []raw
	if err := json.Unmarshal(b.Result, &rows); err != nil {
		v, e := decode[struct {
			Items []raw `json:"items"`
		}](b.Result)
		if e != nil || v.Items == nil {
			return nil, errors.New("版本列表结构不匹配")
		}
		rows = v.Items
	}
	if rows == nil {
		return nil, errors.New("版本列表缺失")
	}
	out := make([]Version, 0, len(rows))
	for _, v := range rows {
		if v.ID == "" {
			return nil, errors.New("版本 ID 缺失")
		}
		out = append(out, Version{ID: text(v.ID, 100), Created: text(v.Metadata.Created, 100), Source: text(v.Metadata.Source, 100)})
	}
	return out, nil
}
func (c *Client) deployment(ctx context.Context, token, account, name string) (*Deployment, error) {
	if !accountPattern.MatchString(account) || !workerPattern.MatchString(name) {
		return nil, errors.New("资源名称或账户无效")
	}
	b, e := c.get(ctx, token, "/accounts/"+account+"/workers/scripts/"+name+"/deployments")
	if e != nil {
		return nil, e
	}
	type rawVersion struct {
		ID         string   `json:"version_id"`
		Percentage *float64 `json:"percentage"`
	}
	type rawDeployment struct {
		ID       string       `json:"id"`
		Versions []rawVersion `json:"versions"`
	}
	rows, e := cfshape.List[rawDeployment](b.Result, "deployments")
	if e != nil {
		return nil, errors.New("部署结构不匹配")
	}
	if len(rows) == 0 {
		return nil, nil
	}
	d := rows[0]
	if d.ID == "" || d.Versions == nil {
		return nil, errors.New("部署结构缺失")
	}
	versions := make([]DeploymentVersion, 0, len(d.Versions))
	for _, v := range d.Versions {
		if v.ID == "" {
			return nil, errors.New("部署版本缺失")
		}
		versions = append(versions, DeploymentVersion{ID: text(v.ID, 100), Percentage: v.Percentage})
	}
	return &Deployment{ID: text(d.ID, 100), Versions: versions}, nil
}
func (c *Client) kv(ctx context.Context, token, account string) (KVList, error) {
	if !accountPattern.MatchString(account) {
		return KVList{}, errors.New("账户 ID 无效")
	}
	rows, complete, e := pages[KV](ctx, c, token, "/accounts/"+account+"/storage/kv/namespaces")
	if e != nil {
		return KVList{}, e
	}
	items := make([]KV, 0, len(rows))
	for _, v := range rows {
		if v.ID == "" {
			complete = false
			continue
		}
		items = append(items, KV{ID: text(v.ID, 100), Title: text(v.Title, 200)})
	}
	return KVList{Items: items, Complete: complete}, nil
}
