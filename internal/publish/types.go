// Package publish implements the explicitly confirmed, isolated Worker release
// workflow. It never updates a Worker name supplied by the user.
package publish

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"
	"unicode/utf8"
)

var accountRE = regexp.MustCompile("^[a-fA-F0-9]{32}$")
var draftRE = regexp.MustCompile("^[a-f0-9]{32}$")
var workerRE = regexp.MustCompile("^workbench-test-[a-f0-9]{24}$")
var uuidRE = regexp.MustCompile("^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$")
var markerRE = regexp.MustCompile("^cw-r05-[a-f0-9]{32}$")

type Artifact struct {
	ID                 string
	Revision           int64
	Source, Date, Hash string
}

func (a Artifact) validate() error {
	if !draftRE.MatchString(a.ID) || a.Revision < 1 || len(a.Source) == 0 || len(a.Source) > 512<<10 || !utf8.ValidString(a.Source) {
		return errors.New("invalid saved draft")
	}
	h := sha256.Sum256([]byte(a.Source))
	if hex.EncodeToString(h[:]) != a.Hash {
		return errors.New("draft checksum mismatch")
	}
	d, e := time.Parse("2006-01-02", a.Date)
	if e != nil || d.Format("2006-01-02") != a.Date || a.Date < "2021-11-02" || a.Date > time.Now().UTC().Format("2006-01-02") {
		return errors.New("invalid compatibility date")
	}
	return nil
}
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}

type RemoteVersion struct{ ID, Marker string }
type Active struct{ ID, Version string }
type Version struct {
	ID       string `json:"id"`
	Marker   string `json:"marker"`
	Hash     string `json:"sha256"`
	Revision int64  `json:"revision"`
}
type Plan struct {
	ID             string `json:"id"`
	Account        string `json:"account"`
	DraftID        string `json:"draft_id"`
	Worker         string `json:"worker"`
	Operation      string `json:"operation"`
	Revision       int64  `json:"revision"`
	Hash           string `json:"sha256"`
	Date           string `json:"compatibility_date"`
	BaseDeployment string `json:"base_deployment"`
	BaseVersion    string `json:"base_version"`
	Target         string `json:"target"`
	Marker         string `json:"marker"`
	Expires        string `json:"expires"`
	Digest         string `json:"digest"`
}

func checksum(p Plan) string {
	p.Digest = ""
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Task struct {
	Operation      string `json:"operation"`
	Worker         string `json:"worker"`
	Marker         string `json:"marker"`
	Hash           string `json:"sha256"`
	Revision       int64  `json:"revision"`
	BaseDeployment string `json:"base_deployment"`
	BaseVersion    string `json:"base_version"`
	Version        string `json:"version"`
	Deployment     string `json:"deployment"`
	Status         string `json:"status"`
	Pending        string `json:"pending"`
	Diagnostic     string `json:"diagnostic,omitempty"`
	CreateRejected bool   `json:"create_rejected,omitempty"`
}
type Endpoint struct {
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}
type State struct {
	Account          string    `json:"account"`
	DraftID          string    `json:"draft_id"`
	Worker           string    `json:"worker"`
	ActiveDeployment string    `json:"active_deployment"`
	ActiveVersion    string    `json:"active_version"`
	Versions         []Version `json:"versions"`
	Plan             *Plan     `json:"plan"`
	Task             *Task     `json:"task"`
	Endpoint         *Endpoint `json:"endpoint,omitempty"`
}

func (s State) known(id string) (Version, bool) {
	for _, v := range s.Versions {
		if v.ID == id {
			return v, true
		}
	}
	return Version{}, false
}
func blocked(t *Task) bool {
	return t != nil && t.Status != "verified" && t.Status != "cancelled" && t.Status != "conflict"
}

type Adapter interface {
	Verify(context.Context) error
	Exists(context.Context, string) (bool, error)
	Current(context.Context, string) (Active, error)
	Endpoint(context.Context, string) (Endpoint, error)
	EnableWorkersDev(context.Context, string) error
	Version(context.Context, string, string) (RemoteVersion, error)
	Find(context.Context, string, string) (*RemoteVersion, error)
	Create(context.Context, string, string, Artifact) error
	Upload(context.Context, string, string, Artifact) (string, error)
	Activate(context.Context, string, string) (string, error)
}
