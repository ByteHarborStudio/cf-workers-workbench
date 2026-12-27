package publish

import (
	"context"
	"errors"
	"time"
)

type Controller struct {
	Store   *Store
	API     Adapter
	Account string
}

func (c Controller) with(ctx context.Context, id string, fn func(*State) error) (State, error) {
	if c.Store == nil || c.API == nil || !accountRE.MatchString(c.Account) || !draftRE.MatchString(id) {
		return State{}, errors.New("invalid isolated publish session")
	}
	var state State
	err := c.Store.withLock(ctx, func() error {
		st, e := c.Store.Load(ctx, c.Account, id)
		if e != nil {
			return e
		}
		e = fn(&st)
		saved, loadErr := c.Store.Load(context.WithoutCancel(ctx), c.Account, id)
		if loadErr != nil {
			return loadErr
		}
		state = saved
		return e
	})
	return state, err
}
func (c Controller) baseline(ctx context.Context, s State) error {
	if !workerRE.MatchString(s.Worker) || !uuidRE.MatchString(s.ActiveDeployment) || !uuidRE.MatchString(s.ActiveVersion) {
		return errors.New("仅支持本软件已核对的隔离测试 Worker")
	}
	expected, ok := s.known(s.ActiveVersion)
	if !ok {
		return errors.New("本地版本记录缺失")
	}
	d, e := c.API.Current(ctx, s.Worker)
	if e != nil || d.ID != s.ActiveDeployment || d.Version != s.ActiveVersion {
		return errors.New("云端部署基线已改变或无法读取")
	}
	v, e := c.API.Version(ctx, s.Worker, d.Version)
	if e != nil || v.ID != expected.ID || v.Marker != expected.Marker {
		return errors.New("当前版本归属无法确认")
	}
	return nil
}

// PublishedEndpoint proves that an enabled endpoint serves the saved artifact.
func (c Controller) PublishedEndpoint(ctx context.Context, artifact Artifact) (Endpoint, error) {
	s, err := c.VerifiedArtifact(ctx, artifact)
	if err != nil {
		return Endpoint{}, err
	}
	endpoint, err := c.API.Endpoint(ctx, s.Worker)
	if err != nil {
		return Endpoint{}, err
	}
	if !endpoint.Enabled || endpoint.URL == "" {
		return Endpoint{}, errors.New("请先启用并核对隔离 Worker 的 workers.dev 地址")
	}
	return endpoint, nil
}

// VerifiedArtifact checks the active deployment against the current saved draft.
func (c Controller) VerifiedArtifact(ctx context.Context, artifact Artifact) (State, error) {
	if err := artifact.validate(); err != nil {
		return State{}, err
	}
	s, err := c.Store.Load(ctx, c.Account, artifact.ID)
	if err != nil {
		return State{}, err
	}
	version, ok := s.known(s.ActiveVersion)
	if s.Task == nil || s.Task.Status != "verified" || !ok || version.Hash != artifact.Hash {
		return State{}, errors.New("请先发布并核对当前节点草稿")
	}
	if err := c.baseline(ctx, s); err != nil {
		return State{}, err
	}
	return s, nil
}

func (c Controller) EnableWorkersDev(ctx context.Context, id, worker, deployment, version string, confirmed bool) (State, error) {
	var endpoint Endpoint
	state, err := c.with(ctx, id, func(s *State) error {
		if !confirmed || worker != s.Worker || deployment != s.ActiveDeployment || version != s.ActiveVersion || s.Task == nil || s.Task.Status != "verified" {
			return errors.New("请确认启用已核对的隔离 Worker 地址")
		}
		if err := c.baseline(ctx, *s); err != nil {
			return err
		}
		current, err := c.API.Endpoint(ctx, worker)
		if err != nil {
			return err
		}
		if current.URL == "" {
			return errors.New("Cloudflare 未返回可启用的 workers.dev 地址")
		}
		if current.Enabled {
			endpoint = current
			return nil
		}
		if err := c.API.EnableWorkersDev(ctx, worker); err != nil {
			return err
		}

		endpoint, err = c.API.Endpoint(ctx, worker)
		if err != nil || !endpoint.Enabled || endpoint.URL != current.URL {
			return errors.New("地址启用结果尚未核对，请重新检查 workers.dev 地址")
		}
		return c.Store.save(context.WithoutCancel(ctx), *s, "workers_dev_enabled")
	})
	if err == nil {
		state.Endpoint = &endpoint
	}
	return state, err
}

func (c Controller) Prepare(ctx context.Context, a Artifact, operation, target string) (State, error) {
	if e := a.validate(); e != nil {
		return State{}, e
	}
	return c.with(ctx, a.ID, func(s *State) error {
		if blocked(s.Task) {
			return errors.New("存在未核对的写入，须先恢复")
		}
		if e := c.API.Verify(ctx); e != nil {
			return e
		}
		id, e := randomHex(16)
		if e != nil {
			return e
		}
		marker, e := randomHex(16)
		if e != nil {
			return e
		}
		p := Plan{ID: id, Account: c.Account, DraftID: a.ID, Operation: operation, Revision: a.Revision, Hash: a.Hash, Date: a.Date, Marker: "cw-r05-" + marker, Expires: time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339Nano)}
		switch operation {
		case "create":
			if s.Worker != "" {
				return errors.New("草稿已绑定隔离测试 Worker，请使用更新")
			}
			suffix, e := randomHex(12)
			if e != nil {
				return e
			}
			p.Worker = "workbench-test-" + suffix
			exists, e := c.API.Exists(ctx, p.Worker)
			if e != nil {
				return e
			}
			if exists {
				return errors.New("随机目标发生冲突，请重新生成")
			}
		case "update", "rollback":
			if e := c.baseline(ctx, *s); e != nil {
				return e
			}
			p.Worker = s.Worker
			p.BaseDeployment = s.ActiveDeployment
			p.BaseVersion = s.ActiveVersion
			if operation == "rollback" {
				v, ok := s.known(target)
				if !ok || target == s.ActiveVersion {
					return errors.New("只能回滚至此前核对的非当前版本")
				}
				observed, e := c.API.Version(ctx, s.Worker, target)
				if e != nil || observed.Marker != v.Marker || observed.ID != v.ID {
					return errors.New("回滚版本归属无法确认")
				}
				p.Target = v.ID
				p.Marker = v.Marker
			}
		default:
			return errors.New("unsupported release operation")
		}
		p.Digest = checksum(p)
		s.Plan = &p
		return c.Store.save(ctx, *s, "plan_created")
	})
}
func (c Controller) Execute(ctx context.Context, a Artifact, id, digest, typedName string, accepted bool) (State, error) {
	if e := a.validate(); e != nil {
		return State{}, e
	}
	return c.with(ctx, a.ID, func(s *State) error {
		if blocked(s.Task) {
			return errors.New("存在未核对的写入，须先恢复")
		}
		p := s.Plan
		if p == nil || !accepted || p.ID != id || p.Digest != digest || p.Digest != checksum(*p) || p.Worker != typedName || p.Account != c.Account || p.DraftID != a.ID || p.Hash != a.Hash || p.Revision != a.Revision || p.Date != a.Date {
			return errors.New("确认内容或草稿已改变")
		}
		expiry, e := time.Parse(time.RFC3339Nano, p.Expires)
		if e != nil || !expiry.After(time.Now().UTC()) {
			return errors.New("发布计划已过期")
		}
		if e = c.API.Verify(ctx); e != nil {
			return e
		}
		if p.Operation == "create" {
			if s.Worker != "" {
				return errors.New("此草稿已有隔离测试 Worker")
			}
			exists, e := c.API.Exists(ctx, p.Worker)
			if e != nil {
				return e
			}
			if exists {
				return errors.New("目标已存在，拒绝覆盖")
			}
		} else {
			if s.Worker != p.Worker || s.ActiveDeployment != p.BaseDeployment || s.ActiveVersion != p.BaseVersion {
				return errors.New("本地部署基线已变化")
			}
			if e = c.baseline(ctx, *s); e != nil {
				return e
			}
		}
		t := &Task{Operation: p.Operation, Worker: p.Worker, Marker: p.Marker, Hash: p.Hash, Revision: p.Revision, BaseDeployment: p.BaseDeployment, BaseVersion: p.BaseVersion, Status: "confirmed"}
		if p.Operation == "rollback" {
			v, ok := s.known(p.Target)
			if !ok || v.Marker != p.Marker {
				return errors.New("回滚版本已改变")
			}
			t.Version = v.ID
			t.Hash = v.Hash
			t.Revision = v.Revision
		}
		s.Task = t
		s.Plan = nil
		if e = c.Store.save(ctx, *s, "confirmed"); e != nil {
			return e
		}
		switch p.Operation {
		case "create":
			if e = c.intent(ctx, s, "create"); e != nil {
				return e
			}
			if e = c.API.Create(ctx, t.Worker, t.Marker, a); e != nil {
				var rejection *cloudHTTPError
				t.CreateRejected = errors.As(e, &rejection) && (rejection.status == 401 || rejection.status == 403)
				return c.uncertain(ctx, s, e)
			}
			return c.observeActivation(ctx, s)
		case "update":
			if e = c.intent(ctx, s, "upload"); e != nil {
				return e
			}
			version, e := c.API.Upload(ctx, t.Worker, t.Marker, a)
			if e != nil || !uuidRE.MatchString(version) {
				return c.uncertain(ctx, s, e)
			}
			v, e := c.API.Version(ctx, t.Worker, version)
			if e != nil || v.ID != version || v.Marker != t.Marker {
				return c.uncertain(ctx, s, e)
			}
			t.Version = version
			t.Pending = ""
			t.Status = "uploaded"
			if e = c.Store.save(context.WithoutCancel(ctx), *s, "upload_ack"); e != nil {
				return e
			}
		case "rollback":
			v, e := c.API.Version(ctx, t.Worker, t.Version)
			if e != nil || v.ID != t.Version || v.Marker != t.Marker {
				t.Status = "conflict"
				if e = c.Store.save(context.WithoutCancel(ctx), *s, "rollback_target_conflict"); e != nil {
					return e
				}
				return errors.New("回滚版本已改变")
			}
		default:
			return errors.New("invalid saved operation")
		}
		// The upload has no traffic effect by itself. Recheck the baseline and
		// authorization immediately before activating; never replace split traffic.
		if e = c.API.Verify(ctx); e != nil {
			return c.conflict(ctx, s)
		}
		if e = c.baseline(ctx, *s); e != nil {
			return c.conflict(ctx, s)
		}
		if e = c.intent(ctx, s, "activate"); e != nil {
			return e
		}
		deployment, e := c.API.Activate(ctx, t.Worker, t.Version)
		if e != nil || !uuidRE.MatchString(deployment) || deployment == t.BaseDeployment {
			return c.uncertain(ctx, s, e)
		}
		t.Deployment = deployment
		if e = c.Store.save(context.WithoutCancel(ctx), *s, "activation_ack"); e != nil {
			return e
		}
		return c.observeActivation(ctx, s)
	})
}
func (c Controller) intent(ctx context.Context, s *State, kind string) error {
	s.Task.Pending = kind
	s.Task.Status = "writing"
	return c.Store.save(ctx, *s, "intent_"+kind)
}
func (c Controller) uncertain(ctx context.Context, s *State, cause error) error {
	s.Task.Status = "recovery_required"
	var rejection *cloudHTTPError
	if s.Task.Diagnostic == "" && errors.As(cause, &rejection) {
		s.Task.Diagnostic = rejection.Error()
	}
	if e := c.Store.save(context.WithoutCancel(ctx), *s, "uncertain_"+s.Task.Pending); e != nil {
		return e
	}
	return errors.New("写入结果不确定，请只读核对；禁止自动重试")
}
func (c Controller) conflict(ctx context.Context, s *State) error {
	s.Task.Status = "conflict"
	if e := c.Store.save(context.WithoutCancel(ctx), *s, "baseline_conflict"); e != nil {
		return e
	}
	return errors.New("部署基线或授权已改变，停止激活")
}
func (c Controller) observeActivation(ctx context.Context, s *State) error {
	t := s.Task
	d, e := c.API.Current(ctx, t.Worker)
	if e != nil || !uuidRE.MatchString(d.ID) || !uuidRE.MatchString(d.Version) || d.ID == t.BaseDeployment || t.Version != "" && d.Version != t.Version || t.Deployment != "" && d.ID != t.Deployment {
		return c.uncertain(ctx, s, e)
	}
	v, e := c.API.Version(ctx, t.Worker, d.Version)
	if e != nil || v.ID != d.Version || v.Marker != t.Marker {
		return c.uncertain(ctx, s, e)
	}
	// Confirm active deployment and exact remote version tag. This is control
	// plane verification only; no automatic HTTP request to the public Worker.
	if old, ok := s.known(d.Version); ok {
		if old.Marker != t.Marker || old.Hash != t.Hash {
			return c.uncertain(ctx, s, nil)
		}
	} else {
		s.Versions = append(s.Versions, Version{ID: d.Version, Marker: t.Marker, Hash: t.Hash, Revision: t.Revision})
	}
	s.Worker = t.Worker
	s.ActiveDeployment = d.ID
	s.ActiveVersion = d.Version
	t.Version = d.Version
	t.Deployment = d.ID
	t.Pending = ""
	t.Status = "verified"
	t.Diagnostic = ""
	t.CreateRejected = false
	return c.Store.save(context.WithoutCancel(ctx), *s, "active_observed")
}

// Reconcile only reads. An observed upload is cancelled before activation.
// Missing or ambiguous remote evidence stays blocked; no writes are replayed.
func (c Controller) Reconcile(ctx context.Context, id string) (State, error) {
	return c.with(ctx, id, func(s *State) error {
		t := s.Task
		if t == nil || !blocked(t) {
			return errors.New("没有待核对任务")
		}
		if e := c.API.Verify(ctx); e != nil {
			return e
		}
		switch t.Pending {
		case "create", "activate":
			if t.Pending == "create" && t.CreateRejected {
				exists, e := c.API.Exists(ctx, t.Worker)
				if e != nil {
					return e
				}
				if !exists {
					t.Pending = ""
					t.Status = "cancelled"
					return c.Store.save(context.WithoutCancel(ctx), *s, "create_rejected_absent")
				}
			}
			return c.observeActivation(ctx, s)
		case "upload":
			v, e := c.API.Find(ctx, t.Worker, t.Marker)
			if e != nil || v == nil || !uuidRE.MatchString(v.ID) || v.Marker != t.Marker {
				return c.uncertain(ctx, s, e)
			}
			t.Version = v.ID
			t.Pending = ""
			t.Status = "cancelled"
			return c.Store.save(context.WithoutCancel(ctx), *s, "upload_observed_cancelled")
		case "":
			if t.Status == "confirmed" || t.Status == "uploaded" {
				t.Status = "cancelled"
				return c.Store.save(context.WithoutCancel(ctx), *s, "stopped_before_write")
			}
		}
		return errors.New("无法确认任务状态")
	})
}
