package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/webhuage-debug/cf-workers-workbench/internal/draft"
	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/localcheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
	"github.com/webhuage-debug/cf-workers-workbench/internal/recheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/storage"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed frontend/public/brand/yunxianxia.png
var appIcon []byte

type App struct {
	credentials     credentialStore
	rememberedToken string
	service         *workbench.Service
	drafts          *draft.Store
	publishing      *publish.Store
	subscription    *subscription.Service
	autoCloud       subscription.AutoPublisher
	recheck         *recheck.Monitor
	domainPlan      *nodeDomainPlan
	ctx             context.Context
	ui              context.Context
	operationMu     sync.Mutex
	liveTest        *liveNodeTest
	pages           pagesWorkflow
	pagesCleanup    pagesCleanupSelection
	provision       subscriptionProvision
	updatePath      string
}

// The UI shares a single interaction gate; enforce the same invariant here
// for callers that bypass the React controls. Never block a second action.
func (a *App) begin() (func(), error) {
	if !a.operationMu.TryLock() {
		return nil, fmt.Errorf("另一项工作正在进行，请等待完成")
	}
	return a.operationMu.Unlock, nil
}

func (a *App) appContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}
func (a *App) ListDrafts() ([]draft.Summary, error)    { return a.drafts.List(a.appContext()) }
func (a *App) GetDraft(id string) (draft.Draft, error) { return a.drafts.Get(a.appContext(), id) }

func (a *App) InspectSubscription(input string) (subscription.Preview, error) {
	return a.subscription.Inspect(input)
}

func (a *App) SubscriptionStatus() (subscription.State, error) {
	return a.subscription.Status()
}

func (a *App) LoadSubscriptionDraft(version int) (string, error) {
	return a.subscription.Draft(version)
}

func (a *App) PublishSubscription(input, digest string) (subscription.State, error) {
	done, err := a.begin()
	if err != nil {
		return subscription.State{}, err
	}
	defer done()
	return a.subscription.Publish(input, digest)
}

func (a *App) RollbackSubscription() (subscription.State, error) {
	done, err := a.begin()
	if err != nil {
		return subscription.State{}, err
	}
	defer done()
	return a.subscription.Rollback()
}

func (a *App) SaveDraft(d draft.Draft) (draft.Draft, error) {
	done, err := a.begin()
	if err != nil {
		return draft.Draft{}, err
	}
	defer done()
	return a.drafts.Save(a.appContext(), d.ID, d.Revision, d.Name, d.Source, d.CompatibilityDate)
}

type NodeDraft struct {
	Draft draft.Draft `json:"draft"`
	Key   string      `json:"key"`
}

func (a *App) NewNodeDraft() (NodeDraft, error) {
	done, err := a.begin()
	if err != nil {
		return NodeDraft{}, err
	}
	defer done()
	key, source, err := nodeprofile.New()
	if err != nil {
		return NodeDraft{}, err
	}
	saved, err := a.drafts.Save(a.appContext(), "", 0, "workers-node", source, localcheck.SmokeCompatibilityDate)
	if err != nil {
		return NodeDraft{}, err
	}
	return NodeDraft{Draft: saved, Key: key}, nil
}

func (a *App) ExportNodeLink(id string, rev int64, key, protocol string) (string, error) {
	if protocol != "vless" && protocol != "trojan" {
		return "", fmt.Errorf("不支持的节点链接类型")
	}
	done, err := a.begin()
	if err != nil {
		return "", err
	}
	defer done()
	return a.nodeConfiguration(id, rev, key, protocol, nil)
}

func (a *App) ExportNodeLinks(id string, rev int64, key string, domain publish.DomainTarget) ([]string, error) {
	done, err := a.begin()
	if err != nil {
		return nil, err
	}
	defer done()
	var target *publish.DomainTarget
	if domain.Zone != "" || domain.Hostname != "" {
		target = &domain
	}
	return a.nodeConfigurations(id, rev, key, []string{"vless", "trojan"}, target)
}

func (a *App) SaveClashConfig(id string, rev int64, key string) (bool, error) {
	return a.saveNodeConfig(id, rev, key, "mihomo", runtime.SaveDialogOptions{
		Title: "保存 Clash Meta / Mihomo 配置", DefaultFilename: "workers-node.yaml",
		Filters: []runtime.FileFilter{{DisplayName: "YAML", Pattern: "*.yaml;*.yml"}},
	}, nil)
}

func (a *App) SaveSingBoxConfig(id string, rev int64, key, protocol string) (bool, error) {
	if protocol != "vless" && protocol != "trojan" {
		return false, fmt.Errorf("不支持的 sing-box 协议类型")
	}
	return a.saveNodeConfig(id, rev, key, "sing-box-"+protocol, runtime.SaveDialogOptions{
		Title: "保存 sing-box 配置", DefaultFilename: "workers-node-" + protocol + ".json",
		Filters: []runtime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
	}, nil)
}

func (a *App) saveNodeConfig(id string, rev int64, key, format string, options runtime.SaveDialogOptions, domain *publish.DomainTarget) (bool, error) {
	done, err := a.begin()
	if err != nil {
		return false, err
	}
	defer done()
	if a.ui == nil {
		return false, fmt.Errorf("桌面文件选择器尚未就绪")
	}
	config, err := a.nodeConfiguration(id, rev, key, format, domain)
	if err != nil {
		return false, err
	}
	filename, err := runtime.SaveFileDialog(a.ui, options)
	if err != nil || filename == "" {
		return false, err
	}
	f, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return false, fmt.Errorf("所选文件已存在，请使用新文件名保存")
	}
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(config)
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	return closeErr == nil, closeErr
}

func (a *App) nodeConfiguration(id string, rev int64, key, format string, domain *publish.DomainTarget) (string, error) {
	configs, err := a.nodeConfigurations(id, rev, key, []string{format}, domain)
	if err != nil {
		return "", err
	}
	return configs[0], nil
}

func (a *App) nodeConfigurations(id string, rev int64, key string, formats []string, domain *publish.DomainTarget) ([]string, error) {
	d, err := a.drafts.Get(a.appContext(), id)
	if err != nil {
		return nil, err
	}
	if d.Revision != rev {
		return nil, fmt.Errorf("草稿已经改变，请重新打开")
	}
	var address string
	formatConfig := nodeprofile.Format
	if domain != nil {
		_, endpoint, err := a.confirmedDomainEndpoint(id, rev, *domain)
		if err != nil {
			return nil, err
		}
		address = endpoint
		formatConfig = nodeprofile.FormatForVerifiedDomain
	} else {
		ctx, c, err := a.publishSession()
		if err != nil {
			return nil, err
		}
		artifact := publish.Artifact{ID: d.ID, Revision: d.Revision, Source: d.Source, Date: d.CompatibilityDate, Hash: d.SHA256}
		endpoint, err := c.PublishedEndpoint(ctx, artifact)
		if err != nil {
			return nil, err
		}
		address = endpoint.URL
	}
	configs := make([]string, 0, len(formats))
	for _, format := range formats {
		config, err := formatConfig(format, address, key, d.Source, d.Name)
		if err != nil {
			return nil, err
		}
		configs = append(configs, config)
	}
	return configs, nil
}
func (a *App) ImportWorker() (string, error) {
	p, e := a.pickFile(runtime.OpenDialogOptions{Title: "导入 JavaScript Worker 单模块", Filters: []runtime.FileFilter{{DisplayName: "JavaScript", Pattern: "*.js;*.mjs"}}})
	if e != nil || p == "" {
		return "", e
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".js" && ext != ".mjs" {
		return "", fmt.Errorf("仅支持 .js 或 .mjs")
	}
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("请选择普通 JavaScript 文件")
	}
	b, e := io.ReadAll(io.LimitReader(f, draft.MaxSource+1))
	if e != nil {
		return "", e
	}
	if len(b) > draft.MaxSource || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return "", fmt.Errorf("文件非有效 UTF-8 或大于 512 KiB")
	}
	return string(b), nil
}
func (a *App) PreviewDraft(id string, revision int64, path string, confirmed bool) (localcheck.Preview, error) {
	if !confirmed {
		return localcheck.Preview{}, fmt.Errorf("请确认执行已保存的源码")
	}
	done, err := a.begin()
	if err != nil {
		return localcheck.Preview{}, err
	}
	defer done()
	d, e := a.drafts.Get(a.appContext(), id)
	if e != nil {
		return localcheck.Preview{}, e
	}
	if d.Revision != revision {
		return localcheck.Preview{}, fmt.Errorf("草稿已改变，请重新打开")
	}
	return localcheck.PreviewSource(a.appContext(), path, d.Source, d.CompatibilityDate, "/")
}
func (a *App) PlanDraft(id string, revision int64) (draft.Plan, error) {
	done, err := a.begin()
	if err != nil {
		return draft.Plan{}, err
	}
	defer done()
	d, e := a.drafts.Get(a.appContext(), id)
	if e != nil {
		return draft.Plan{}, e
	}
	if d.Revision != revision {
		return draft.Plan{}, fmt.Errorf("草稿已改变，请重新打开")
	}
	p, e := a.service.Preflight(d.Name)
	if e != nil {
		return draft.Plan{}, e
	}
	latest, e := a.drafts.Get(a.appContext(), id)
	if e != nil || latest.Revision != revision {
		return draft.Plan{}, fmt.Errorf("预检期间草稿已改变")
	}
	return draft.BuildPlan(d, p)
}
func (a *App) publishSession() (context.Context, publish.Controller, error) {
	ctx, account, client, e := a.service.PublishSession()
	if e != nil {
		return nil, publish.Controller{}, e
	}
	if a.publishing == nil {
		return nil, publish.Controller{}, fmt.Errorf("发布数据库不可用")
	}
	return ctx, publish.Controller{Store: a.publishing, API: client, Account: account}, nil
}
func (a *App) artifact(id string, rev int64) (publish.Artifact, error) {
	d, e := a.drafts.Get(a.appContext(), id)
	if e != nil {
		return publish.Artifact{}, e
	}
	if d.Revision != rev {
		return publish.Artifact{}, fmt.Errorf("草稿已经改变，请重新打开")
	}
	return publish.Artifact{ID: d.ID, Revision: d.Revision, Source: d.Source, Date: d.CompatibilityDate, Hash: d.SHA256}, nil
}
func (a *App) PublishState(id string) (publish.State, error) {
	ctx, c, e := a.publishSession()
	if e != nil {
		return publish.State{}, e
	}
	return c.Store.Load(ctx, c.Account, id)
}

type WorkersDevCheck struct {
	publish.State
	Reachability *workbench.ConnectionCheck `json:"reachability,omitempty"`
}

func (a *App) CheckWorkersDev(id string) (publish.State, error) {
	view, err := a.workersDev(id, false)
	return view.State, err
}

func (a *App) ProbeWorkersDev(id string) (WorkersDevCheck, error) {
	return a.workersDev(id, true)
}

func (a *App) DiagnoseNodeLines(id string, revision int64) (linecheck.Report, error) {
	done, err := a.begin()
	if err != nil {
		return linecheck.Report{}, err
	}
	defer done()
	artifact, err := a.artifact(id, revision)
	if err != nil {
		return linecheck.Report{}, err
	}
	if !strings.HasPrefix(artifact.Source, nodeprofile.SourcePrefix) {
		return linecheck.Report{}, fmt.Errorf("请打开工作台创建的节点草稿")
	}
	ctx, controller, err := a.publishSession()
	if err != nil {
		return linecheck.Report{}, err
	}
	endpoint, err := controller.PublishedEndpoint(ctx, artifact)
	if err != nil {
		return linecheck.Report{}, err
	}
	return linecheck.CheckWorkersDev(ctx, endpoint.URL)
}

func (a *App) workersDev(id string, probe bool) (WorkersDevCheck, error) {
	done, err := a.begin()
	if err != nil {
		return WorkersDevCheck{}, err
	}
	defer done()
	ctx, c, err := a.publishSession()
	if err != nil {
		return WorkersDevCheck{}, err
	}
	state, err := c.Store.Load(ctx, c.Account, id)
	if err != nil {
		return WorkersDevCheck{}, err
	}
	if state.Worker == "" || state.Task == nil || state.Task.Status != "verified" {
		return WorkersDevCheck{}, fmt.Errorf("请先核对隔离 Worker 的活动部署")
	}
	endpoint, err := c.API.Endpoint(ctx, state.Worker)
	if err != nil {
		return WorkersDevCheck{}, err
	}
	state.Endpoint = &endpoint
	result := WorkersDevCheck{State: state}
	if probe && endpoint.Enabled && endpoint.URL != "" {
		check := workbench.CheckPublicHTTPS(ctx, endpoint.URL)
		result.Reachability = &check
	}
	return result, nil
}
func (a *App) EnableWorkersDev(id, worker, deployment, version string, confirmed bool) (publish.State, error) {
	done, err := a.begin()
	if err != nil {
		return publish.State{}, err
	}
	defer done()
	ctx, c, err := a.publishSession()
	if err != nil {
		return publish.State{}, err
	}
	return c.EnableWorkersDev(ctx, id, worker, deployment, version, confirmed)
}
func (a *App) PreparePublish(id string, revision int64, operation, target string) (publish.State, error) {
	done, err := a.begin()
	if err != nil {
		return publish.State{}, err
	}
	defer done()
	d, e := a.artifact(id, revision)
	if e != nil {
		return publish.State{}, e
	}
	ctx, c, e := a.publishSession()
	if e != nil {
		return publish.State{}, e
	}
	return c.Prepare(ctx, d, operation, target)
}
func (a *App) ExecutePublish(id string, revision int64, planID, digest, typedName string, accepted bool) (publish.State, error) {
	done, err := a.begin()
	if err != nil {
		return publish.State{}, err
	}
	defer done()
	d, e := a.artifact(id, revision)
	if e != nil {
		return publish.State{}, e
	}
	ctx, c, e := a.publishSession()
	if e != nil {
		return publish.State{}, e
	}
	return c.Execute(ctx, d, planID, digest, typedName, accepted)
}
func (a *App) ReconcilePublish(id string) (publish.State, error) {
	done, err := a.begin()
	if err != nil {
		return publish.State{}, err
	}
	defer done()
	ctx, c, e := a.publishSession()
	if e != nil {
		return publish.State{}, e
	}
	return c.Reconcile(ctx, id)
}

func (a *App) ChooseWorkerd() (string, error) {
	options := runtime.OpenDialogOptions{Title: "选择已安装的官方 workerd"}
	if goruntime.GOOS == "windows" {
		options.Filters = []runtime.FileFilter{{DisplayName: "workerd 程序", Pattern: "workerd.exe;workerd"}}
	}
	path, err := a.pickFile(options)
	if err != nil || path == "" {
		return "", err
	}
	return localcheck.Resolve(path)
}

func (a *App) pickFile(options runtime.OpenDialogOptions) (string, error) {
	done, err := a.begin()
	if err != nil {
		return "", err
	}
	defer done()
	if a.ui == nil {
		return "", fmt.Errorf("桌面文件选择器尚未就绪")
	}
	return runtime.OpenFileDialog(a.ui, options)
}
func (a *App) LocalCheck(path string) (localcheck.Result, error) {
	done, err := a.begin()
	if err != nil {
		return localcheck.Result{}, err
	}
	defer done()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return localcheck.Run(ctx, path)
}

func (a *App) Connect(token string) (workbench.Session, error) {
	done, err := a.begin()
	if err != nil {
		return workbench.Session{}, err
	}
	defer done()
	a.rememberedToken = ""
	return a.service.Connect(token)
}
func (a *App) Disconnect() error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	if err := a.clearRememberedAccount(); err != nil {
		return err
	}
	a.service.Disconnect()
	return nil
}

type accountSelection struct {
	workbench.Session
	Notice string `json:"notice,omitempty"`
}

func (a *App) SelectAccount(id string) (accountSelection, error) {
	done, err := a.begin()
	if err != nil {
		return accountSelection{}, err
	}
	defer done()
	session, err := a.service.SelectAccount(id)
	if err != nil {
		return accountSelection{}, err
	}
	return accountSelection{Session: session, Notice: a.rememberSelectedAccount(id)}, nil
}
func (a *App) ListWorkers() (workbench.WorkerList, error) { return a.service.ListWorkers() }
func (a *App) ListVersions(name string) ([]workbench.Version, error) {
	return a.service.ListVersions(name)
}
func (a *App) ListKV() (workbench.KVList, error)                  { return a.service.ListKV() }
func (a *App) Preflight(name string) (workbench.Preflight, error) { return a.service.Preflight(name) }
func (a *App) ListEvents() ([]workbench.Event, error)             { return a.service.ListEvents() }
func (a *App) ListPublishEvents() ([]publish.Event, error) {
	ctx, c, e := a.publishSession()
	if e != nil {
		return nil, e
	}
	return c.Store.Events(ctx, c.Account)
}
func (a *App) CloudConnection() (workbench.ConnectionCheck, error) {
	done, err := a.begin()
	if err != nil {
		return workbench.ConnectionCheck{}, err
	}
	defer done()
	return workbench.CheckConnection(a.appContext()), nil
}

func run(live *liveNodeTest) error {
	// Portable mode is explicitly selected for tests or a writable USB/folder.
	// Normal launches keep data in the per-user config directory.
	data := os.Getenv("CFWORKBENCH_DATA_DIR")
	if data == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		data = filepath.Join(config, "CFWorkersWorkbench-R05.1-Test")
	}
	if !filepath.IsAbs(data) {
		return fmt.Errorf("CFWORKBENCH_DATA_DIR must be an absolute directory")
	}
	j, err := storage.Open(filepath.Join(data, "workbench.sqlite"))
	if err != nil {
		return err
	}
	defer j.Close()
	drafts, err := draft.Open(filepath.Join(data, "drafts.sqlite"))
	if err != nil {
		return err
	}
	defer drafts.Close()
	publishing, err := publish.Open(filepath.Join(data, "publish.sqlite"))
	if err != nil {
		return err
	}
	defer publishing.Close()
	subs, err := subscription.Open(filepath.Join(data, "subscriptions.sqlite"))
	if err != nil {
		return err
	}
	defer subs.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{service: workbench.NewService(ctx, workbench.NewClient(), j), drafts: drafts, publishing: publishing,
		subscription: subs, ctx: ctx, liveTest: live, credentials: newCredentialStore(data)}
	monitor, err := recheck.Open(ctx, filepath.Join(data, "recheck.sqlite"), subs.RecheckTargets, app.planSubscriptionRecheck)
	if err != nil {
		return err
	}
	defer monitor.Close()
	app.recheck = monitor
	defer func() {
		app.pages.mu.Lock()
		defer app.pages.mu.Unlock()
		app.pages.closeSubscription()
	}()
	title := "云线匣 · v" + softwareVersion()
	if live != nil {
		title = "云线匣 · 节点现场实测"
	}
	return wails.Run(&options.App{
		Title: title,
		Width: 1120, Height: 760, MinWidth: 840, MinHeight: 580,
		BackgroundColour: &options.RGBA{R: 244, G: 247, B: 250, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		Windows:          &windows.Options{Theme: windows.Light, WebviewUserDataPath: filepath.Join(data, "webview")},
		Linux:            &linux.Options{Icon: appIcon, WebviewGpuPolicy: linux.WebviewGpuPolicyNever},
		OnStartup: func(ui context.Context) {
			app.ui = ui
			app.service.SetExpirationHandler(func(revision uint64) { runtime.EventsEmit(ui, "workbench:auth-expired", revision) })
		},
		OnDomReady: func(context.Context) {
			if live != nil {
				_ = app.StartLiveNodeTest()
			}
		},
		OnShutdown: func(context.Context) { app.autoCloud.Disable(); app.service.Disconnect(); cancel() },
		Bind:       []interface{}{app},
	})
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--check-cloud" {
		if len(os.Args) != 3 {
			os.Exit(2)
		}
		os.Exit(runCloudDiagnostic(os.Args[2], workbench.CheckConnection))
	}
	// Exercise the same Go binding in the actual compiled EXE. Exclusive report
	// creation prevents overwriting a pre-existing file or unrelated user data.
	if len(os.Args) == 4 && os.Args[1] == "--self-test" {
		f, e := os.OpenFile(os.Args[3], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			os.Exit(2)
		}
		self := &App{service: workbench.NewService(context.Background(), workbench.NewClient(), nil)}
		_, authErr := self.Connect("test")
		_, readErr := self.ListWorkers()
		_, logErr := self.ListPublishEvents()
		connection, _ := self.CloudConnection()
		result, e := self.LocalCheck(os.Args[2])
		database, dbErr := draft.Open(":memory:")
		draftOK := false
		previewStatus := 0
		previewMatched := false
		publishBlocked := false
		concurrentBlocked := false
		if dbErr == nil {
			self.drafts = database
			d, saveErr := self.SaveDraft(draft.Draft{Name: "hello-worker", Source: "export default { fetch() { return new Response('R05 real draft',{status:201}); } };", CompatibilityDate: localcheck.SmokeCompatibilityDate})
			if saveErr == nil {
				if release, lockErr := self.begin(); lockErr == nil {
					_, editErr := self.SaveDraft(d)
					disconnectErr := self.Disconnect()
					_, publishErr := self.ExecutePublish(d.ID, d.Revision, "invalid", "invalid", "invalid", true)
					concurrentBlocked = editErr != nil && disconnectErr != nil && publishErr != nil
					release()
				}
				_, prepareErr := self.PreparePublish(d.ID, d.Revision, "create", "")
				_, executeErr := self.ExecutePublish(d.ID, d.Revision, "invalid", "invalid", "invalid", true)
				publishBlocked = prepareErr != nil && executeErr != nil
				loaded, loadErr := self.GetDraft(d.ID)
				draftOK = loadErr == nil && loaded == d
				preview, previewErr := self.PreviewDraft(d.ID, d.Revision, os.Args[2], true)
				previewStatus = preview.HTTPStatus
				previewMatched = previewErr == nil && preview.Body == "R05 real draft" && previewStatus == 201
			}
			database.Close()
		}
		report := struct {
			Result                        localcheck.Result         `json:"result"`
			InvalidTokenBlocked           bool                      `json:"invalid_token_blocked"`
			UnauthenticatedReadBlocked    bool                      `json:"unauthenticated_read_blocked"`
			UnauthenticatedPublishBlocked bool                      `json:"unauthenticated_publish_blocked"`
			UnauthenticatedLogBlocked     bool                      `json:"unauthenticated_log_blocked"`
			ConcurrentOperationBlocked    bool                      `json:"concurrent_operation_blocked"`
			Connection                    workbench.ConnectionCheck `json:"cloud_connection"`
			DraftSaveLoad                 bool                      `json:"draft_save_load"`
			DraftPreviewStatus            int                       `json:"draft_preview_http_status"`
			DraftPreviewMatched           bool                      `json:"draft_preview_matched"`
			Error                         string                    `json:"error,omitempty"`
		}{Result: result, InvalidTokenBlocked: authErr != nil && authErr.Error() == "API Token 格式无效", UnauthenticatedReadBlocked: readErr != nil, UnauthenticatedPublishBlocked: publishBlocked, UnauthenticatedLogBlocked: logErr != nil, ConcurrentOperationBlocked: concurrentBlocked, Connection: connection, DraftSaveLoad: draftOK, DraftPreviewStatus: previewStatus, DraftPreviewMatched: previewMatched}
		if e != nil {
			report.Error = e.Error()
		}
		encodeErr := json.NewEncoder(f).Encode(report)
		closeErr := f.Close()
		if e != nil || encodeErr != nil || closeErr != nil || !report.InvalidTokenBlocked || !report.UnauthenticatedReadBlocked || !report.UnauthenticatedLogBlocked || !draftOK || !previewMatched || !publishBlocked || !concurrentBlocked {
			os.Exit(1)
		}
		return
	}
	var live *liveNodeTest
	if len(os.Args) == 4 && os.Args[1] == "--test-subscription" {
		var err error
		live, err = openLiveNodeTest(os.Args[2], os.Args[3])
		if err != nil {
			fmt.Fprintln(os.Stderr, "Live test startup failed:", err)
			os.Exit(1)
		}
	}
	if err := run(live); err != nil {
		fmt.Fprintln(os.Stderr, "Workbench startup failed:", err)
		os.Exit(1)
	}
}
