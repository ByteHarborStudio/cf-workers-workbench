package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
)

const SubscriptionServiceBinding = "SUBSCRIPTION_SERVICE"

var subscriptionWorkerName = regexp.MustCompile(`^workbench-sub-[a-f0-9]{24}$`)

func (c *Cloud) subscriptionScript(name string) (string, error) {
	if !subscriptionWorkerName.MatchString(name) {
		return "", errors.New("需要工作台生成的隔离订阅 Worker 名称")
	}
	return "/accounts/" + c.account + "/workers/scripts/" + name, nil
}

// CreateSubscriptionWorker uploads the packaged modules and initializes the
// SQLite namespace in the same request. Pages provides the public route.
func (c *Cloud) CreateSubscriptionWorker(ctx context.Context, name, secret, index, source string) error {
	path, err := c.subscriptionScript(name)
	if err != nil {
		return err
	}
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(secret) || index == "" || source == "" {
		return errors.New("订阅 Worker 配置无效")
	}
	exists, err := c.scriptExists(ctx, name)
	if err != nil {
		return err
	}
	if exists {
		return errors.New("订阅 Worker 名称已存在")
	}
	const class = "SubscriptionStore"
	metadata := map[string]any{
		"main_module": "index.mjs", "compatibility_date": "2025-06-01",
		"bindings": []map[string]string{
			{"type": "durable_object_namespace", "name": "SUBSCRIPTION", "class_name": class},
			{"type": "secret_text", "name": "ADMIN_SECRET", "text": secret},
		},
		"migrations": map[string]any{
			"new_tag": "v1", "steps": []map[string][]string{{"new_sqlite_classes": {class}}},
		},
		"tags": []string{name},
	}
	data, kind, err := packageModules(metadata,
		workerModule{"index.mjs", index}, workerModule{"subscription.mjs", source})
	if err != nil {
		return err
	}
	out, err := c.request(ctx, http.MethodPut, path, kind, bytes.NewReader(data), true)
	if err != nil {
		return err
	}
	var created struct{ ID string }
	if json.Unmarshal(out.Result, &created) != nil || created.ID != name {
		return errors.New("Cloudflare 未确认订阅 Worker")
	}
	return nil
}

func (c *Cloud) ConfirmSubscriptionWorker(ctx context.Context, name string) error {
	path, err := c.subscriptionScript(name)
	if err != nil {
		return err
	}
	out, err := c.request(ctx, http.MethodGet, path+"/settings", "", nil, false)
	if err != nil {
		return err
	}
	var settings struct{ Tags []string }
	if json.Unmarshal(out.Result, &settings) != nil || !slices.Contains(settings.Tags, name) {
		return errors.New("订阅 Worker 与本次开通计划不匹配")
	}
	return nil
}

func (c *Cloud) CreateSubscriptionPages(ctx context.Context, name, worker string) (PagesProject, error) {
	if !IsWorkbenchPagesProject(name) || !subscriptionWorkerName.MatchString(worker) {
		return PagesProject{}, errors.New("订阅 Pages 项目配置无效")
	}
	body, err := json.Marshal(map[string]any{
		"name": name, "production_branch": pagesBranch,
		"deployment_configs": map[string]any{"production": map[string]any{
			"services": map[string]any{SubscriptionServiceBinding: map[string]string{"service": worker, "environment": "production"}},
		}},
	})
	if err != nil {
		return PagesProject{}, err
	}
	out, err := c.request(ctx, http.MethodPost, c.pagesBase(), "application/json", bytes.NewReader(body), false)
	if err != nil {
		return PagesProject{}, err
	}
	return decodePagesProject(out, name)
}

func (c *Cloud) DeploySubscriptionPages(ctx context.Context, name, marker, worker, source string) (PagesDeployment, error) {
	if !subscriptionWorkerName.MatchString(worker) {
		return PagesDeployment{}, errors.New("订阅 Worker 名称无效")
	}
	return c.deployPages(ctx, name, marker, source, worker)
}

func SubscriptionWriteRejected(err error) bool {
	var failure *cloudHTTPError
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}
