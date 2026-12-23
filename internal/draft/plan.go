package draft

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

// Plan is a read-only review of the exact source revision and actual observed
// Cloudflare account state. It is not an execution authorization.
type Plan struct {
	DraftID           string                `json:"draft_id"`
	Revision          int64                 `json:"revision"`
	Name              string                `json:"name"`
	Account           string                `json:"account"`
	SourceSHA256      string                `json:"source_sha256"`
	SourceBytes       int                   `json:"source_bytes"`
	CompatibilityDate string                `json:"compatibility_date"`
	Operation         string                `json:"operation"`
	Deployment        *workbench.Deployment `json:"deployment"`
	ListingComplete   bool                  `json:"listing_complete"`
	CanExecute        bool                  `json:"can_execute"`
	Blockers          []string              `json:"blockers"`
	Expires           string                `json:"expires"`
	Digest            string                `json:"digest"`
}

func BuildPlan(d Draft, p workbench.Preflight) (Plan, error) {
	if err := Validate(d.Name, d.Source, d.CompatibilityDate); err != nil {
		return Plan{}, err
	}
	h := sha256.Sum256([]byte(d.Source))
	if d.SHA256 != hex.EncodeToString(h[:]) || p.Name != d.Name || p.Account == "" || d.Revision < 1 || !idPattern.MatchString(d.ID) {
		return Plan{}, errors.New("草稿或远程目标已改变")
	}
	operation := "unknown"
	if p.Exists {
		operation = "update"
	} else if p.ListingComplete {
		operation = "create"
	}
	blockers := append([]string{}, p.Blockers...)
	if !p.ListingComplete {
		blockers = append(blockers, "资源列表不完整，不能确认目标")
	}
	if p.Exists && p.Deployment == nil {
		blockers = append(blockers, "现有项目部署基线未确认")
	}
	if p.Deployment != nil && (len(p.Deployment.Versions) != 1 || p.Deployment.Versions[0].Percentage == nil || *p.Deployment.Versions[0].Percentage != 100) {
		blockers = append(blockers, "多版本或未知流量比例不支持自动替换")
	}
	blockers = append(blockers, "当前为只读发布计划，未开放真实云端写入")
	plan := Plan{DraftID: d.ID, Revision: d.Revision, Name: d.Name, Account: p.Account, SourceSHA256: d.SHA256, SourceBytes: len(d.Source), CompatibilityDate: d.CompatibilityDate, Operation: operation, Deployment: p.Deployment, ListingComplete: p.ListingComplete, CanExecute: false, Blockers: blockers, Expires: time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339)}
	b, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, err
	}
	digest := sha256.Sum256(b)
	plan.Digest = hex.EncodeToString(digest[:])
	return plan, nil
}
