package linecheck

import (
	"net/netip"
	"regexp"
)

var workersHost = regexp.MustCompile(`^workbench-test-[a-f0-9]{24}\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.workers\.dev$`)

func validWorkersHost(host string) bool {
	return workersHost.MatchString(host)
}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func publicAddresses(addresses []netip.Addr) []netip.Addr {
	seen := make(map[netip.Addr]bool, len(addresses))
	var ips []netip.Addr
	for _, address := range addresses {
		ip := address.Unmap()
		if seen[ip] || !isPublic(ip) {
			continue
		}
		seen[ip] = true
		ips = append(ips, ip)
	}
	return ips
}

func isPublic(ip netip.Addr) bool {
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range nonPublic {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
