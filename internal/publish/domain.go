package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

type DomainTarget struct {
	Zone     string `json:"zone"`
	Hostname string `json:"hostname"`
}

type DomainCheck struct {
	DomainTarget
	Worker string `json:"worker"`
	Status string `json:"status"`
	URL    string `json:"url,omitempty"`
	ZoneID string `json:"-"`
}

type workerDomain struct {
	ID          string `json:"id"`
	ZoneID      string `json:"zone_id"`
	ZoneName    string `json:"zone_name"`
	Hostname    string `json:"hostname"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Enabled     *bool  `json:"enabled"`
}

func canonicalDNSName(value string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
}

func (target DomainTarget) validate() (DomainTarget, error) {
	target.Zone, target.Hostname = canonicalDNSName(target.Zone), canonicalDNSName(target.Hostname)
	if !validDNSName(target.Zone) || !validDNSName(target.Hostname) ||
		!strings.HasSuffix(target.Hostname, "."+target.Zone) ||
		target.Zone == "workers.dev" || strings.HasSuffix(target.Zone, ".workers.dev") {
		return DomainTarget{}, errors.New("请填写已接入 Cloudflare 的域名和它的独立测试子域名")
	}
	return target, nil
}

func validDNSName(value string) bool {
	labels := strings.Split(value, ".")
	if len(value) > 253 || len(labels) < 2 || net.ParseIP(value) != nil {
		return false
	}
	for _, label := range labels {
		if !subdomainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (c *Cloud) InspectDomain(ctx context.Context, target DomainTarget, worker string) (DomainCheck, error) {
	target, err := target.validate()
	if err != nil {
		return DomainCheck{}, err
	}
	if !workerRE.MatchString(worker) {
		return DomainCheck{}, errors.New("请选择工作台已核对的隔离 Worker")
	}
	zoneID, err := c.activeZone(ctx, target.Zone)
	if err != nil {
		return DomainCheck{}, err
	}
	check := DomainCheck{DomainTarget: target, Worker: worker, ZoneID: zoneID}
	domain, err := c.findDomain(ctx, target.Hostname)
	if err != nil {
		return DomainCheck{}, err
	}
	if domain != nil {
		if domain.matches(check) {
			check.Status, check.URL = "bound", "https://"+target.Hostname
		} else {
			check.Status = "occupied"
		}
		return check, nil
	}
	query := url.Values{"name.exact": {target.Hostname}}
	res, err := c.request(ctx, "GET", "/zones/"+zoneID+"/dns_records?"+query.Encode(), "", nil, false)
	if err != nil {
		return DomainCheck{}, fmt.Errorf("读取子域名 DNS 记录失败，请核对令牌的 DNS 读取权限。%w", err)
	}
	records, err := domainList[struct{ Name string }](res)
	if err != nil {
		return DomainCheck{}, err
	}
	check.Status = "available"
	if len(records) != 0 {
		check.Status = "dns_conflict"
	}
	return check, nil
}

func (c *Cloud) activeZone(ctx context.Context, zone string) (string, error) {
	query := url.Values{"name": {zone}, "account.id": {c.account}, "status": {"active"}}
	res, err := c.request(ctx, "GET", "/zones?"+query.Encode(), "", nil, false)
	if err != nil {
		return "", fmt.Errorf("读取域名失败，请核对令牌的区域读取权限。%w", err)
	}
	zones, err := domainList[struct {
		ID, Name, Status string
		Account          struct{ ID string }
	}](res)
	if err != nil {
		return "", err
	}
	if len(zones) != 1 || zones[0].Name != zone || zones[0].Status != "active" ||
		zones[0].Account.ID != c.account || !accountRE.MatchString(zones[0].ID) {
		return "", errors.New("在当前账户找不到该已激活的域名")
	}
	return zones[0].ID, nil
}

func (c *Cloud) findDomain(ctx context.Context, hostname string) (*workerDomain, error) {
	query := url.Values{"hostname": {hostname}}
	res, err := c.request(ctx, "GET", c.domainsPath()+"?"+query.Encode(), "", nil, false)
	if err != nil {
		return nil, err
	}
	domains, err := domainList[workerDomain](res)
	if err != nil {
		return nil, err
	}
	var found *workerDomain
	for _, domain := range domains {
		domain.Hostname = canonicalDNSName(domain.Hostname)
		domain.ZoneName = canonicalDNSName(domain.ZoneName)
		if domain.Hostname != hostname {
			continue
		}
		if found == nil {
			// Domain IDs are opaque strings and are never used as account IDs.
			found = &domain
		} else if !found.sameBinding(domain) {
			return nil, errors.New("Cloudflare 返回了多条不同的同名域名绑定记录")
		}
	}
	return found, nil
}

func domainList[T any](res envelope) ([]T, error) {
	var list []T
	if json.Unmarshal(res.Result, &list) != nil || list == nil ||
		(res.ResultInfo.TotalPages != nil && *res.ResultInfo.TotalPages > 1) ||
		(res.ResultInfo.TotalCount != nil && *res.ResultInfo.TotalCount > len(list)) {
		return nil, errors.New("未能完整核对 Cloudflare 记录")
	}
	return list, nil
}

func (c *Cloud) domainsPath() string { return "/accounts/" + c.account + "/workers/domains" }

func (domain workerDomain) enabled() bool {
	// Cloudflare documents true as the default for enabled.
	return domain.Enabled == nil || *domain.Enabled
}

func (domain workerDomain) sameBinding(other workerDomain) bool {
	return domain.ID != "" && domain.ID == other.ID &&
		domain.ZoneID == other.ZoneID && domain.ZoneName == other.ZoneName &&
		domain.Hostname == other.Hostname && domain.Service == other.Service &&
		domain.Environment == other.Environment && domain.enabled() == other.enabled()
}

func (domain workerDomain) matches(check DomainCheck) bool {
	return domain.Hostname == check.Hostname && (domain.ZoneName == "" || domain.ZoneName == check.Zone) &&
		domain.ZoneID == check.ZoneID && domain.Service == check.Worker && domain.enabled() &&
		(domain.Environment == "" || domain.Environment == "production")
}

// AttachDomain accepts the fresh result of InspectDomain. Cloudflare's attach
// operation creates the managed DNS record for a hostname without a conflict.
func (c *Cloud) AttachDomain(ctx context.Context, check DomainCheck) (DomainCheck, error) {
	if check.Status != "available" || !workerRE.MatchString(check.Worker) || !accountRE.MatchString(check.ZoneID) {
		return DomainCheck{}, errors.New("需重新核对可绑定的测试子域名")
	}
	body, err := json.Marshal(map[string]any{
		"hostname": check.Hostname, "zone_id": check.ZoneID, "service": check.Worker,
		"enabled": true, "previews_enabled": false,
	})
	if err != nil {
		return DomainCheck{}, err
	}
	_, writeErr := c.request(ctx, "PUT", c.domainsPath(), "application/json", bytes.NewReader(body), false)
	domain, readErr := c.findDomain(ctx, check.Hostname)
	if readErr == nil && domain != nil && domain.matches(check) {
		check.Status, check.URL = "bound", "https://"+check.Hostname
		return check, nil
	}
	if writeErr != nil {
		return DomainCheck{}, fmt.Errorf("本次绑定未核对成功。请先重新预检。%w", writeErr)
	}
	if readErr != nil {
		return DomainCheck{}, fmt.Errorf("Cloudflare 已接收绑定请求，请重新预检核对结果。%w", readErr)
	}
	return DomainCheck{}, errors.New("Cloudflare 已接收绑定请求，请重新预检核对结果")
}
