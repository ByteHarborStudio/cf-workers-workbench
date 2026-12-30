package subscription

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
)

type AutoState struct {
	Enabled bool        `json:"enabled"`
	Running bool        `json:"running"`
	Origin  string      `json:"origin"`
	Notice  string      `json:"notice"`
	Cloud   *CloudState `json:"cloud,omitempty"`
}

type autoTarget struct {
	remote      *Remote
	confirmed   CloudState
	lastPayload [32]byte
	cancel      context.CancelFunc
}

// AutoPublisher authorizes one target for the current desktop session only.
type AutoPublisher struct {
	mu     sync.Mutex
	target *autoTarget
	state  AutoState
}

func (p *AutoPublisher) State() AutoState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *AutoPublisher) Enable(ctx context.Context, remote *Remote, expected int) error {
	confirmed, err := remote.Status(ctx)
	if err != nil {
		return err
	}
	if confirmed.Revision != expected {
		return errCloudConflict
	}
	if confirmed.URL == "" {
		return errors.New("请先发布并启用云端订阅地址")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target != nil {
		return errors.New("自动更新已启用，请先停用当前服务")
	}
	p.target = &autoTarget{remote: remote, confirmed: confirmed}
	p.state = AutoState{Enabled: true, Origin: remote.origin, Cloud: &confirmed, Notice: "等待下一轮定时复测。"}
	return nil
}

func (p *AutoPublisher) Disable() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop("已停用复测后自动更新。")
}

// stop runs with the mutex held. Only a later explicit Enable can install a new target.
func (p *AutoPublisher) stop(notice string) {
	if p.target != nil && p.target.cancel != nil {
		p.target.cancel()
	}
	p.target = nil
	p.state.Enabled = false
	p.state.Running = false
	p.state.Notice = notice
}

// Observe records a confirmed manual update to the configured cloud service.
func (p *AutoPublisher) Observe(remote *Remote, cloud CloudState, failure error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	target := p.target
	if target == nil || target.remote.origin != remote.origin {
		return
	}
	if failure != nil {
		if needsConfirmation(failure) {
			p.stop(failure.Error() + "，自动更新已暂停。")
		}
		return
	}
	p.state.Cloud = &cloud
	if cloud.URL == "" {
		p.stop("云端地址已撤销，自动更新已暂停。")
		return
	}
	target.confirmed = cloud
	target.lastPayload = [32]byte{}
	p.state.Notice = "云端状态已更新，等待下一轮定时复测。"
}

func (p *AutoPublisher) CheckBaseline(remote *Remote, actual CloudState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target != nil && p.target.remote.origin == remote.origin &&
		(actual.Revision != p.target.confirmed.Revision || actual.URL != p.target.confirmed.URL) {
		p.state.Cloud = &actual
		p.stop("检测到云端订阅被其他操作更改，自动更新已暂停。")
	}
}

// Plan ties a scheduled round to the authorization that was active when it started.
func (p *AutoPublisher) Plan(service *Service) func(context.Context, int, []int) string {
	p.mu.Lock()
	target := p.target
	p.mu.Unlock()
	if target == nil {
		return nil
	}
	return func(ctx context.Context, version int, passed []int) string {
		return p.afterRecheck(ctx, service, target, version, passed)
	}
}

func (p *AutoPublisher) afterRecheck(ctx context.Context, service *Service, target *autoTarget, version int, passed []int) string {
	p.mu.Lock()
	if p.target != target || p.state.Running || ctx.Err() != nil {
		p.mu.Unlock()
		return "本轮自动更新未执行。"
	}
	if len(passed) == 0 {
		p.state.Notice = "本轮没有通过线路，继续提供上次发布的订阅。"
		notice := p.state.Notice
		p.mu.Unlock()
		return notice
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	target.cancel = cancel
	baseline, lastPayload := target.confirmed, target.lastPayload
	p.state.Running = true
	p.state.Notice = "正在核对并更新云端订阅。"
	p.mu.Unlock()

	cloud, digest, changed, err := target.remote.publishPassing(ctx, service, baseline, lastPayload, version, passed)
	notice := "通过的线路与云端订阅一致。"
	if err != nil {
		notice = err.Error() + "。"
	} else if changed {
		notice = fmt.Sprintf("已自动发布 %d 条通过线路。", cloud.Count)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target != target {
		return notice
	}
	target.cancel = nil
	p.state.Running = false
	if err != nil && needsConfirmation(err) {
		notice = err.Error() + "，自动更新已暂停。"
		p.stop(notice)
		return notice
	}
	if err == nil {
		target.confirmed, target.lastPayload = cloud, digest
		p.state.Cloud = &cloud
	}
	p.state.Notice = notice
	return notice
}

func needsConfirmation(err error) bool {
	return errors.Is(err, errCloudConflict) || errors.Is(err, errCloudUnconfirmed) || errors.Is(err, errCloudAuth)
}

func (r *Remote) publishPassing(ctx context.Context, service *Service, baseline CloudState, lastPayload [32]byte, version int, passed []int) (CloudState, [32]byte, bool, error) {
	profiles, err := service.passingProfiles(version, passed)
	if err != nil {
		return CloudState{}, [32]byte{}, false, err
	}
	digest := sha256.Sum256([]byte(profiles.Base64))
	if digest == lastPayload {
		cloud, err := r.Status(ctx)
		if err == nil && (cloud.Revision != baseline.Revision || cloud.URL != baseline.URL) {
			err = errCloudConflict
		}
		return cloud, digest, false, err
	}
	if err := ctx.Err(); err != nil {
		return CloudState{}, digest, false, errors.New("本轮自动更新已取消")
	}
	cloud, err := r.perform(ctx, remoteAction{Operation: "publish", Expected: baseline.Revision, Profiles: profiles})
	if err == nil && cloud.URL != baseline.URL {
		err = errCloudConflict
	}
	return cloud, digest, err == nil, err
}

func (s *Service) passingProfiles(version int, indices []int) (*remoteProfiles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.currentRevision(version)
	if err != nil {
		return nil, err
	}
	if len(indices) == 0 {
		return nil, errors.New("本轮没有通过线路")
	}
	selected := make([]entry, 0, len(indices))
	previous := -1
	for _, index := range indices {
		if index <= previous || index >= len(current.entries) || current.entries[index].ws == nil {
			return nil, errors.New("复测结果与本机订阅不匹配")
		}
		selected = append(selected, current.entries[index])
		previous = index
	}
	generated, err := buildRevision(selected)
	if err != nil {
		return nil, err
	}
	return profilesFor(generated), nil
}
