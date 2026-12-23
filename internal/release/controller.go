// Package release coordinates version uploads, activation, and rollback.
// No desktop binding supplies write evidence in R04.1.
package release

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

var uuid = regexp.MustCompile("^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$")
var accountID = regexp.MustCompile("^[a-fA-F0-9]{32}$")
var isolatedName = regexp.MustCompile("^workbench-r04-[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$")

type Scope struct{ Account, Worker string }
type Evidence struct {
	Scope                                  Scope
	WriteVerified, CostConfirmed, Isolated bool
	Expires                                time.Time
}
type Gate struct {
	Scope             Scope
	Base, BaseVersion string
	Evidence          Evidence
}
type Deployment struct{ ID, Version string }
type Version struct {
	ID, Marker string
	Activated  bool
}
type Health struct {
	Status  int
	Matched bool
}
type Adapter interface {
	Current(context.Context) (Deployment, error)
	Upload(context.Context, Gate, string) (Version, error)
	Activate(context.Context, Gate, string) (Deployment, error)
	FindVersion(context.Context, string) (*Version, error)
	Verify(context.Context, string) (Health, error)
}
type Plan struct {
	ID, Operation, Target, Marker, Base, BaseVersion, Digest string
	Expires                                                  time.Time
}
type Task struct {
	ID, Operation, Base, BaseVersion, Marker, Version, Deployment, Pending, Status string
	Health                                                                         *Health
}
type State struct {
	Scope Scope
	Plan  *Plan
	Task  *Task
	Known []Version
}

type Store interface {
	Lock(context.Context) (func(), error)
	Load(context.Context) (State, error)
	Save(context.Context, State, string) error
}
type Controller struct {
	scope    Scope
	adapter  Adapter
	store    Store
	evidence func(context.Context, Scope) (Evidence, error)
	mu       sync.Mutex
	now      func() time.Time
}

func New(scope Scope, adapter Adapter, store Store, evidence func(context.Context, Scope) (Evidence, error)) (*Controller, error) {
	if !accountID.MatchString(scope.Account) || !isolatedName.MatchString(scope.Worker) || adapter == nil || store == nil || evidence == nil {
		return nil, errors.New("invalid isolated release scope or dependency")
	}
	return &Controller{scope: scope, adapter: adapter, store: store, evidence: evidence, now: time.Now}, nil
}
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("secure random unavailable")
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func digest(p Plan) string {
	p.Digest = ""
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func terminal(s string) bool { return s == "verified" || s == "conflict" || s == "cancelled" }
func (c *Controller) with(ctx context.Context, f func(*State) error) (State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	unlock, err := c.store.Lock(ctx)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	s, err := c.store.Load(ctx)
	if err != nil {
		return State{}, err
	}
	if s.Scope != c.scope {
		return State{}, errors.New("storage scope mismatch")
	}
	err = f(&s)
	// Reload persisted truth, never report a state that failed to commit.
	saved, readErr := c.store.Load(context.WithoutCancel(ctx))
	if readErr != nil {
		return State{}, readErr
	}
	return saved, err
}
func (c *Controller) gate(ctx context.Context, base, version string) (Gate, Deployment, error) {
	e, err := c.evidence(ctx, c.scope)
	if err != nil || e.Scope != c.scope || !e.WriteVerified || !e.CostConfirmed || !e.Isolated || !e.Expires.After(c.now()) {
		return Gate{}, Deployment{}, errors.New("write permission, cost or isolation evidence missing")
	}
	d, err := c.adapter.Current(ctx)
	if err != nil || !uuid.MatchString(d.ID) || !uuid.MatchString(d.Version) || (base != "" && (d.ID != base || d.Version != version)) {
		return Gate{}, Deployment{}, errors.New("deployment baseline unknown or changed")
	}
	return Gate{Scope: c.scope, Base: d.ID, BaseVersion: d.Version, Evidence: e}, d, nil
}
func (c *Controller) Plan(ctx context.Context, operation, target string) (State, error) {
	return c.with(ctx, func(s *State) error {
		if s.Task != nil && !terminal(s.Task.Status) {
			return errors.New("unfinished release requires reconciliation")
		}
		if operation != "deploy" && operation != "rollback" {
			return errors.New("unsupported operation")
		}
		_, d, err := c.gate(ctx, "", "")
		if err != nil {
			return err
		}
		p := Plan{ID: newID(), Operation: operation, Marker: newID(), Base: d.ID, BaseVersion: d.Version, Expires: c.now().Add(2 * time.Minute).UTC()}
		if operation == "rollback" {
			for _, v := range s.Known {
				if v.Activated && v.ID == target && target != d.Version {
					p.Target = v.ID
					p.Marker = v.Marker
					break
				}
			}
			if p.Target == "" {
				return errors.New("rollback requires a previously verified activated version")
			}
		}
		p.Digest = digest(p)
		s.Plan = &p
		return c.store.Save(ctx, *s, "plan_created")
	})
}
func (c *Controller) Execute(ctx context.Context, id, approval string) (State, error) {
	return c.with(ctx, func(s *State) error {
		if s.Task != nil && !terminal(s.Task.Status) {
			return errors.New("unfinished release requires reconciliation")
		}
		p := s.Plan
		if p == nil || p.ID != id || p.Digest != approval || p.Digest != digest(*p) || !p.Expires.After(c.now()) {
			return errors.New("release plan expired or changed")
		}
		if _, _, err := c.gate(ctx, p.Base, p.BaseVersion); err != nil {
			return err
		}
		s.Task = &Task{ID: newID(), Operation: p.Operation, Base: p.Base, BaseVersion: p.BaseVersion, Marker: p.Marker, Version: p.Target, Status: "confirmed"}
		s.Plan = nil
		if err := c.store.Save(ctx, *s, "confirmed"); err != nil {
			return err
		}
		if p.Operation == "deploy" {
			if err := c.write(ctx, s, "upload"); err != nil {
				return err
			}
		} else {
			s.Task.Status = "uploaded"
			if err := c.store.Save(ctx, *s, "rollback_target"); err != nil {
				return err
			}
		}
		if err := c.write(ctx, s, "activate"); err != nil {
			return err
		}
		return c.verify(ctx, s)
	})
}
func (c *Controller) write(ctx context.Context, s *State, kind string) error {
	t := s.Task
	if t.Pending != "" {
		return errors.New("previous write uncertain")
	}
	g, _, err := c.gate(ctx, t.Base, t.BaseVersion)
	if err != nil {
		t.Status = "conflict"
		if save := c.store.Save(context.WithoutCancel(ctx), *s, "baseline_or_evidence_conflict"); save != nil {
			return save
		}
		return err
	}
	t.Pending = kind
	t.Status = "writing"
	if err = c.store.Save(ctx, *s, "write_intent_"+kind); err != nil {
		return err
	}
	var remoteID string
	if kind == "upload" {
		v, e := c.adapter.Upload(ctx, g, t.Marker)
		err = e
		if e == nil && uuid.MatchString(v.ID) && v.Marker == t.Marker {
			remoteID = v.ID
		}
	} else {
		d, e := c.adapter.Activate(ctx, g, t.Version)
		err = e
		if e == nil && uuid.MatchString(d.ID) && d.ID != t.Base && d.Version == t.Version {
			remoteID = d.ID
		}
	}
	// Any uncertain result is durable, including timeout and invalid acknowledgements.
	if err != nil || remoteID == "" {
		t.Status = "recovery_required"
		if save := c.store.Save(context.WithoutCancel(ctx), *s, "write_result_uncertain"); save != nil {
			return save
		}
		return errors.New("write result uncertain; read-only reconciliation required")
	}
	return c.ack(context.WithoutCancel(ctx), s, kind, remoteID)
}
func (c *Controller) ack(ctx context.Context, s *State, kind, id string) error {
	t := s.Task
	t.Pending = ""
	if kind == "upload" {
		t.Version = id
		t.Status = "uploaded"
		found := false
		for _, v := range s.Known {
			if v.ID == id {
				found = true
				if v.Marker != t.Marker {
					return errors.New("version identity conflict")
				}
			}
		}
		if !found {
			s.Known = append(s.Known, Version{ID: id, Marker: t.Marker})
		}
	} else {
		t.Deployment = id
		t.Status = "activated"
	}
	return c.store.Save(ctx, *s, "write_ack_"+kind)
}
func (c *Controller) verify(ctx context.Context, s *State) error {
	t := s.Task
	t.Status = "verifying"
	if err := c.store.Save(context.WithoutCancel(ctx), *s, "verify_start"); err != nil {
		return err
	}
	d, err := c.adapter.Current(ctx)
	t.Health = nil
	t.Status = "verification_pending"
	if err == nil {
		if d.ID != t.Deployment || d.Version != t.Version {
			t.Status = "conflict"
		} else {
			h, e := c.adapter.Verify(ctx, t.Marker)
			if e == nil {
				t.Health = &h
				if h.Status == 200 && h.Matched {
					t.Status = "verified"
					for i := range s.Known {
						if s.Known[i].ID == t.Version && s.Known[i].Marker == t.Marker {
							s.Known[i].Activated = true
						}
					}
				}
			}
		}
	}
	return c.store.Save(context.WithoutCancel(ctx), *s, t.Status)
}

// Reconcile reads remote state only. Never repeats a POST, even if the upload
// was observed and activation had not yet begun.
func (c *Controller) Reconcile(ctx context.Context) (State, error) {
	return c.with(ctx, func(s *State) error {
		t := s.Task
		if t == nil || terminal(t.Status) {
			return errors.New("no recoverable release")
		}
		if t.Pending == "upload" {
			v, e := c.adapter.FindVersion(ctx, t.Marker)
			if e != nil || v == nil || !uuid.MatchString(v.ID) || v.Marker != t.Marker {
				t.Status = "recovery_required"
				return c.store.Save(context.WithoutCancel(ctx), *s, "upload_not_proven")
			}
			if e = c.ack(context.WithoutCancel(ctx), s, "upload", v.ID); e != nil {
				return e
			}
		} else if t.Pending == "activate" {
			d, e := c.adapter.Current(ctx)
			if e != nil || !uuid.MatchString(d.ID) || d.ID == t.Base || d.Version != t.Version {
				t.Status = "recovery_required"
				return c.store.Save(context.WithoutCancel(ctx), *s, "activation_not_proven")
			}
			if e = c.ack(context.WithoutCancel(ctx), s, "activate", d.ID); e != nil {
				return e
			}
		} else if t.Pending != "" {
			return errors.New("unknown write intent")
		}
		if t.Status == "confirmed" || t.Status == "uploaded" {
			t.Status = "cancelled"
			return c.store.Save(context.WithoutCancel(ctx), *s, "stopped_before_activation")
		}
		return c.verify(ctx, s)
	})
}
