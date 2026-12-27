package workbench

import (
	"context"
	"errors"
	"sync"

	"github.com/webhuage-debug/cf-workers-workbench/internal/cfshape"
	"github.com/webhuage-debug/cf-workers-workbench/internal/publish"
)

type Service struct {
	mu        sync.Mutex
	client    *Client
	journal   Journal
	root      context.Context
	ctx       context.Context
	cancel    context.CancelFunc
	epoch     uint64
	token     string
	accounts  []Account
	selected  *Account
	onExpired func(uint64)
}

func NewService(root context.Context, client *Client, journal Journal) *Service {
	if root == nil {
		root = context.Background()
	}
	if client == nil {
		client = NewClient()
	}
	s := &Service{client: client, journal: journal, root: root, accounts: make([]Account, 0)}
	s.ctx, s.cancel = context.WithCancel(root)
	return s
}
func (s *Service) resetLocked() {
	s.cancel()
	s.ctx, s.cancel = context.WithCancel(s.root)
	s.epoch++
	s.token = ""
	s.accounts = make([]Account, 0)
	s.selected = nil
}
func (s *Service) snapshotLocked() Session {
	a := append(make([]Account, 0, len(s.accounts)), s.accounts...)
	var selected *Account
	if s.selected != nil {
		v := *s.selected
		selected = &v
	}
	return Session{Accounts: a, Account: selected, Revision: s.epoch}
}

func (s *Service) SetExpirationHandler(handler func(uint64)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onExpired = handler
}

func (s *Service) handleAuthError(q scope, err error) error {
	if errors.Is(err, cfshape.ErrUnauthorized) {
		if !errors.Is(s.client.verify(q.ctx, q.token), cfshape.ErrTokenInactive) {
			return err
		}
	} else if !errors.Is(err, cfshape.ErrTokenInactive) {
		return err
	}

	s.mu.Lock()
	if s.stillLocked(q) != nil {
		s.mu.Unlock()
		return err
	}
	s.resetLocked()
	revision, notify := s.epoch, s.onExpired
	s.mu.Unlock()
	if notify != nil {
		notify(revision)
	}
	return cfshape.ErrTokenInactive
}
func (s *Service) Connect(token string) (Session, error) {
	s.mu.Lock()
	s.resetLocked()
	ctx, epoch := s.ctx, s.epoch
	s.mu.Unlock()
	if !tokenPattern.MatchString(token) {
		return Session{}, errors.New("API Token 格式无效")
	}
	if e := s.client.verify(ctx, token); e != nil {
		return Session{}, e
	}
	accounts, complete, e := s.client.accounts(ctx, token)
	if e != nil {
		return Session{}, e
	}
	if len(accounts) == 0 {
		return Session{}, errors.New("未发现可访问账户")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch || ctx.Err() != nil {
		return Session{}, errors.New("授权状态已变化")
	}
	s.token = token
	s.accounts = accounts
	if len(accounts) == 1 && complete {
		a := accounts[0]
		s.selected = &a
	}
	return s.snapshotLocked(), nil
}
func (s *Service) Disconnect() { s.mu.Lock(); defer s.mu.Unlock(); s.resetLocked() }
func (s *Service) SelectAccount(id string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" {
		return Session{}, errors.New("请先连接账户")
	}
	for _, a := range s.accounts {
		if a.ID == id {
			s.cancel()
			s.ctx, s.cancel = context.WithCancel(s.root)
			s.epoch++
			s.selected = &a
			return s.snapshotLocked(), nil
		}
	}
	return Session{}, errors.New("账户未授权")
}

type scope struct {
	ctx            context.Context
	token, account string
	epoch          uint64
}

func (s *Service) capture() (scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" || s.selected == nil {
		return scope{}, errors.New("请先连接并选择账户")
	}
	return scope{ctx: s.ctx, token: s.token, account: s.selected.ID, epoch: s.epoch}, nil
}

// PublishSession never exposes the token to the Wails frontend. A switch or
// disconnect cancels the captured account context.
func (s *Service) PublishSession() (context.Context, string, *publish.Cloud, error) {
	q, e := s.capture()
	if e != nil {
		return nil, "", nil, e
	}
	c, e := publish.NewCloud(q.account, q.token, func(err error) { s.handleAuthError(q, err) })
	if e != nil {
		return nil, "", nil, e
	}
	return q.ctx, q.account, c, nil
}
func (s *Service) still(q scope) error { s.mu.Lock(); defer s.mu.Unlock(); return s.stillLocked(q) }
func (s *Service) stillLocked(q scope) error {
	if q.epoch != s.epoch || q.ctx.Err() != nil || s.selected == nil || s.selected.ID != q.account {
		return errors.New("账户状态已变化，请重新查询")
	}
	return nil
}
func (s *Service) ListWorkers() (WorkerList, error) {
	q, e := s.capture()
	if e != nil {
		return WorkerList{}, e
	}
	r, e := s.client.workers(q.ctx, q.token, q.account)
	if e != nil {
		return WorkerList{}, s.handleAuthError(q, e)
	}
	if e = s.still(q); e != nil {
		return WorkerList{}, e
	}
	return r, nil
}
func (s *Service) ListVersions(name string) ([]Version, error) {
	q, e := s.capture()
	if e != nil {
		return nil, e
	}
	r, e := s.client.versions(q.ctx, q.token, q.account, name)
	if e != nil {
		return nil, s.handleAuthError(q, e)
	}
	if e = s.still(q); e != nil {
		return nil, e
	}
	return r, nil
}
func (s *Service) ListKV() (KVList, error) {
	q, e := s.capture()
	if e != nil {
		return KVList{}, e
	}
	r, e := s.client.kv(q.ctx, q.token, q.account)
	if e != nil {
		return KVList{}, s.handleAuthError(q, e)
	}
	if e = s.still(q); e != nil {
		return KVList{}, e
	}
	return r, nil
}
func (s *Service) Preflight(name string) (Preflight, error) {
	if !workerPattern.MatchString(name) {
		return Preflight{}, errors.New("Worker 名称无效")
	}
	q, e := s.capture()
	if e != nil {
		return Preflight{}, e
	}
	if e = s.client.verify(q.ctx, q.token); e != nil {
		return Preflight{}, s.handleAuthError(q, e)
	}
	if e = s.still(q); e != nil {
		return Preflight{}, e
	}
	list, e := s.client.workers(q.ctx, q.token, q.account)
	if e != nil {
		return Preflight{}, s.handleAuthError(q, e)
	}
	if e = s.still(q); e != nil {
		return Preflight{}, e
	}
	p := Preflight{Account: q.account, Name: name, ListingComplete: list.Complete, Versions: make([]Version, 0), CanDeploy: false, Blockers: []string{"写权限尚未核验", "套餐及费用额度未知", "独立测试资源归属尚未核验", "真实云端写入未开放"}}
	for _, w := range list.Items {
		if w.Name == name {
			p.Exists = true
			break
		}
	}
	if p.Exists {
		p.Deployment, e = s.client.deployment(q.ctx, q.token, q.account, name)
		if e != nil {
			return Preflight{}, s.handleAuthError(q, e)
		}
		if e = s.still(q); e != nil {
			return Preflight{}, e
		}
		p.Versions, e = s.client.versions(q.ctx, q.token, q.account, name)
		if e != nil {
			return Preflight{}, s.handleAuthError(q, e)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = s.stillLocked(q); e != nil {
		return Preflight{}, e
	}
	if s.journal == nil {
		return Preflight{}, errors.New("任务日志不可用")
	}
	if s.journal.Record(q.account, name, "preflight", "blocked") != nil {
		return Preflight{}, errors.New("无法持久化预检日志")
	}
	return p, nil
}
func (s *Service) ListEvents() ([]Event, error) {
	q, e := s.capture()
	if e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = s.stillLocked(q); e != nil {
		return nil, e
	}
	if s.journal == nil {
		return nil, errors.New("任务日志不可用")
	}
	r, e := s.journal.List(q.account)
	if e != nil {
		return nil, errors.New("无法读取任务日志")
	}
	if r == nil {
		r = make([]Event, 0)
	}
	return r, nil
}
