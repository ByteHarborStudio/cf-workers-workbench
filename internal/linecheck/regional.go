package linecheck

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const (
	regionalMaxIPs       = 64
	regionalRelayIPs     = 16
	regionalAlternatives = 3
)

type RegionalRoute struct {
	IP       string `json:"ip"`
	Colo     string `json:"colo"`
	Protocol string `json:"protocol"`
	Latency  int64  `json:"latency_ms"`
	Spread   int64  `json:"spread_ms"`
	Source   string `json:"source"`
	Backup   bool   `json:"backup"`
	Download int64  `json:"download_bytes_per_second,omitempty"`
}

type RegionalReport struct {
	Tested        int                    `json:"tested"`
	SourceLimited bool                   `json:"source_limited"`
	Routes        []RegionalRoute        `json:"routes"`
	Sources       []RegionalSourceReport `json:"sources"`
}

var rayColo = regexp.MustCompile(`^[0-9a-fA-F]{16,32}-([A-Z]{3})$`)

func CheckRegional(ctx context.Context, endpoint, input string, key uuid.UUID) (RegionalReport, error) {
	return CheckRegionalPool(ctx, []RegionalSource{{Endpoint: endpoint, Key: key}}, input)
}

func rankRegions(routes []RegionalRoute) []RegionalRoute {
	sort.Slice(routes, func(i, j int) bool {
		a, b := routes[i], routes[j]
		if a.Colo != b.Colo {
			return a.Colo < b.Colo
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		if a.Download != b.Download {
			return a.Download > b.Download
		}
		if a.Latency != b.Latency {
			return a.Latency < b.Latency
		}
		if a.Spread != b.Spread {
			return a.Spread < b.Spread
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.IP < b.IP
	})
	best := make([]RegionalRoute, 0, len(routes))
	for first := 0; first < len(routes); {
		end := first + 1
		for end < len(routes) && routes[end].Colo == routes[first].Colo && routes[end].Protocol == routes[first].Protocol {
			end++
		}
		group := len(best)
		best = append(best, routes[first])
		for len(best)-group < regionalAlternatives {
			index, score := -1, -1
			for i := first + 1; i < end; i++ {
				if next := routeDiversity(routes[i], best[group:]); next > score {
					index, score = i, next
				}
			}
			if index < 0 {
				break
			}
			alternate := routes[index]
			alternate.Backup = true
			best = append(best, alternate)
		}
		first = end
	}
	return best
}

func routeDiversity(candidate RegionalRoute, selected []RegionalRoute) int {
	newNetwork, newSource := true, true
	for _, route := range selected {
		if route.Source == candidate.Source {
			if route.IP == candidate.IP {
				return -1
			}
			newSource = false
		}
		newNetwork = newNetwork && differentNetwork(route.IP, candidate.IP)
	}
	if !newNetwork {
		return 0
	}
	if newSource {
		return 2
	}
	return 1
}

func differentNetwork(a, b string) bool {
	first, errA := netip.ParseAddr(a)
	second, errB := netip.ParseAddr(b)
	if errA != nil || errB != nil {
		return false
	}
	if first.BitLen() != second.BitLen() {
		return true
	}
	bits := 48
	if first.Is4() {
		bits = 24
	}
	return !netip.PrefixFrom(first, bits).Masked().Contains(second)
}

func cloudflarePrefixes(ctx context.Context) ([]netip.Prefix, error) {
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.cloudflare.com/client/v4/ips", nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var body struct {
		Success bool
		Result  struct {
			IPv4 []string `json:"ipv4_cidrs"`
			IPv6 []string `json:"ipv6_cidrs"`
		}
	}
	if response.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(response.Body, 32<<10)).Decode(&body) != nil || !body.Success {
		return nil, errors.New("无法读取 Cloudflare 官方 IP 网段")
	}
	var prefixes []netip.Prefix
	for _, text := range append(body.Result.IPv4, body.Result.IPv6...) {
		if prefix, err := netip.ParsePrefix(text); err == nil {
			prefixes = append(prefixes, prefix.Masked())
		}
	}
	if len(prefixes) == 0 {
		return nil, errors.New("Cloudflare 未返回 IP 网段")
	}
	return prefixes, nil
}

func inPrefixes(ip netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func samplePrefixes(prefixes []netip.Prefix) []netip.Addr {
	samples := make([]netip.Addr, 0, regionalMaxIPs)
	for range 4 {
		for _, prefix := range prefixes {
			if len(samples) == regionalMaxIPs {
				return samples
			}
			if !prefix.Addr().Is4() || prefix.Bits() > 24 {
				continue
			}
			base := prefix.Addr().As4()
			var random [4]byte
			if _, err := rand.Read(random[:]); err != nil {
				continue
			}
			for i := range base {
				hostBits := max(0, min(8, (i+1)*8-prefix.Bits()))
				base[i] |= random[i] & byte((1<<hostBits)-1)
			}
			samples = append(samples, netip.AddrFrom4(base))
		}
	}
	return samples
}

func (route RegionalRoute) Path() string {
	if route.Protocol == "vless" {
		return nodeprofile.VLESSPath
	}
	return nodeprofile.TrojanPath
}
