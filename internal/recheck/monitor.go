package recheck

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

const runTimeout = 4 * time.Minute
const runLease = runTimeout + time.Minute
const probeTimeout = 8 * time.Second
const workers = 8

type Source func() (int, []subscription.RecheckTarget, error)
type measure func(context.Context, nodeprofile.WSNode) linecheck.PinnedResult
type AfterScheduled func(ctx context.Context, version int, passing []int) string

type Status struct {
	Version        int           `json:"version"`
	Count          int           `json:"count"`
	Eligible       int           `json:"eligible"`
	Interval       int           `json:"interval_minutes"`
	NextAt         int64         `json:"next_at"`
	Running        bool          `json:"running"`
	RunningVersion int           `json:"running_version"`
	Notice         string        `json:"notice"`
	History        []Summary     `json:"history"`
	Download       DownloadState `json:"download"`
}

type Monitor struct {
	store          *store
	source         Source
	probe          measure
	after          func() AfterScheduled
	ctx            context.Context
	cancel         context.CancelFunc
	mu             sync.Mutex
	closed         bool
	work           sync.WaitGroup
	downloadProbe  downloadMeasure
	downloadCancel context.CancelFunc
	downloadNotice string
}

func Open(ctx context.Context, path string, source Source, after func() AfterScheduled) (*Monitor, error) {
	return openMonitor(ctx, path, source, linecheck.VerifySubscriptionNode, after)
}

func openMonitor(ctx context.Context, path string, source Source, probe measure, after func() AfterScheduled) (*Monitor, error) {
	db, err := openStore(path)
	if err != nil {
		return nil, errors.New("无法打开线路复测数据库")
	}
	ctx, cancel := context.WithCancel(ctx)
	m := &Monitor{store: db, source: source, probe: probe, after: after, ctx: ctx, cancel: cancel, downloadProbe: linecheck.MeasureDownload}
	m.work.Add(1)
	go m.schedule()
	return m, nil
}

func (m *Monitor) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.cancel()
	m.mu.Unlock()
	m.work.Wait()
	_ = m.store.db.Close()
}

func (m *Monitor) Status() (Status, error) {
	version, targets, err := m.source()
	if err != nil {
		return Status{}, err
	}
	state, err := m.store.schedule(m.ctx)
	if err != nil {
		return Status{}, errors.New("无法读取线路复测设置")
	}
	history, err := m.store.summaries(m.ctx)
	if err != nil {
		return Status{}, errors.New("无法读取线路复测历史")
	}
	download, err := m.downloadState(targets)
	if err != nil {
		return Status{}, errors.New("无法读取持续下载测速历史")
	}
	return Status{
		Version: version, Count: len(targets), Eligible: countEligible(targets), Interval: state.interval,
		NextAt: state.nextAt, Running: time.Now().UnixMilli() < state.leaseUntil, RunningVersion: state.runningVersion,
		Notice: state.notice, History: history, Download: download,
	}, nil
}

func (m *Monitor) Detail(id int64) (Detail, error) {
	detail, err := m.store.detail(m.ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, errors.New("该轮复测记录已不存在，请刷新历史")
	}
	if err != nil {
		return Detail{}, errors.New("无法读取本轮复测详情")
	}
	return detail, nil
}

func (m *Monitor) Configure(minutes int) error {
	switch minutes {
	case 0, 15, 30, 60, 120:
	default:
		return errors.New("请选择受支持的复测间隔")
	}
	if err := m.store.configure(m.ctx, minutes, time.Now()); err != nil {
		return errors.New("无法保存定时复测设置")
	}
	return nil
}

func (m *Monitor) Start() error { return m.start("manual", time.Now()) }

func (m *Monitor) schedule() {
	defer m.work.Done()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			state, err := m.store.schedule(m.ctx)
			if err == nil && state.interval > 0 && now.UnixMilli() >= max(state.nextAt, state.leaseUntil) {
				_ = m.start("scheduled", now)
			}
		}
	}
}

func (m *Monitor) start(trigger string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return errors.New("线路复测已关闭")
	}
	version, targets, err := m.source()
	var notice string
	switch {
	case err != nil:
		notice = "无法读取当前本机订阅。"
	case countEligible(targets) == 0:
		notice = "当前本机订阅没有可复测的 WebSocket/TLS 节点。"
	}
	manual := trigger == "manual"
	if notice != "" && manual {
		return errors.New(notice)
	}
	runID, err := m.store.claim(m.ctx, now, version, manual)
	if err != nil {
		return errors.New("无法启动线路复测")
	}
	if runID == 0 {
		if manual {
			return errors.New("已有线路复测或持续下载测速正在进行")
		}
		return nil
	}
	var after AfterScheduled
	if !manual && m.after != nil && notice == "" {
		after = m.after()
	}
	m.work.Add(1)
	go m.run(runID, now, version, trigger, targets, notice, after)
	return nil
}

func (m *Monitor) run(runID int64, started time.Time, version int, trigger string, targets []subscription.RecheckTarget, notice string, after AfterScheduled) {
	defer m.work.Done()
	var round *storedRound
	if notice == "" {
		ctx, cancel := context.WithTimeout(m.ctx, runTimeout)
		results := collect(ctx, targets, m.probe)
		switch {
		case m.ctx.Err() != nil:
			notice = "工作台已关闭，本轮复测未完成。"
		case ctx.Err() != nil:
			notice = "本轮复测超时，请重试。"
		default:
			round = &storedRound{Summary: Summary{
				Version: version, Trigger: trigger, StartedAt: started.UnixMilli(), EndedAt: time.Now().UnixMilli(),
			}, Results: results}
			for _, item := range results {
				if item.Stage == "unsupported" {
					round.Skipped++
					continue
				}
				round.Tested++
				if item.Stage == "passed" {
					round.Passed++
				}
			}
		}
		cancel()
	}
	if round != nil && after != nil {
		state, err := m.store.schedule(m.ctx)
		if err == nil && state.interval > 0 {
			passing := make([]int, 0, round.Passed)
			for index, item := range round.Results {
				if item.Stage == "passed" {
					passing = append(passing, index)
				}
			}
			ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
			round.CloudNotice = after(ctx, version, passing)
			cancel()
		}
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.store.finish(writeCtx, runID, time.Now(), round, notice); err != nil && round != nil {
		_ = m.store.finish(writeCtx, runID, time.Now(), nil, "本轮复测记录未能保存。")
	}
}

func countEligible(targets []subscription.RecheckTarget) int {
	count := 0
	for _, target := range targets {
		if target.Profile != nil {
			count++
		}
	}
	return count
}

func collect(ctx context.Context, targets []subscription.RecheckTarget, probe measure) []Result {
	results := make([]Result, len(targets))
	jobs := make(chan int, len(targets))
	for i, target := range targets {
		results[i] = Result{Label: target.Label, Endpoint: target.Endpoint, Protocol: target.Protocol, Stage: "unsupported"}
		if target.Profile != nil {
			jobs <- i
		}
	}
	close(jobs)
	var pending sync.WaitGroup
	for range min(workers, len(jobs)) {
		pending.Add(1)
		go func() {
			defer pending.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				trial, cancel := context.WithTimeout(ctx, probeTimeout)
				measured := probe(trial, *targets[i].Profile)
				if trial.Err() == context.DeadlineExceeded && measured.HTTPStatus != 204 {
					measured.Stage = "budget"
				}
				cancel()
				stage := measured.Stage
				if stage == "" {
					stage = "relay"
					if measured.HTTPStatus == 204 {
						stage = "passed"
					}
				}
				results[i].Stage, results[i].HTTPStatus = stage, measured.HTTPStatus
				results[i].Colo, results[i].DurationMS = measured.Colo, measured.DurationMS
			}
		}()
	}
	pending.Wait()
	return results
}
