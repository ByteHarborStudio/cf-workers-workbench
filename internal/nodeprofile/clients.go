package nodeprofile

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// WSNode describes the TCP proxy supported by the Workers node template.
type WSNode struct {
	Name       string
	Protocol   string
	Server     string
	Port       int
	Credential string
	SNI        string
	Host       string
	Path       string
}

func (node WSNode) Link() string {
	query := url.Values{"security": {"tls"}, "sni": {node.SNI}, "type": {"ws"}, "host": {node.Host}, "path": {node.Path}}
	if node.Protocol == "vless" {
		query.Set("encryption", "none")
	}
	link := url.URL{Scheme: node.Protocol, User: url.User(node.Credential), Host: net.JoinHostPort(node.Server, strconv.Itoa(node.Port)), RawQuery: query.Encode(), Fragment: node.Name}
	return link.String()
}

const selectorName = "Workers"

func Mihomo(nodes []WSNode) string {
	var config strings.Builder
	config.WriteString("mixed-port: 7890\nallow-lan: false\nbind-address: 127.0.0.1\nmode: rule\nproxies:\n")
	names := profileNames(nodes)
	for i, node := range nodes {
		fmt.Fprintf(&config, "  - name: %s\n    type: %s\n    server: %s\n    port: %d\n",
			strconv.Quote(names[i]), node.Protocol, strconv.Quote(node.Server), node.Port)
		if node.Protocol == "vless" {
			fmt.Fprintf(&config, "    uuid: %s\n    tls: true\n    servername: %s\n", strconv.Quote(node.Credential), strconv.Quote(node.SNI))
		} else {
			fmt.Fprintf(&config, "    password: %s\n    sni: %s\n", strconv.Quote(node.Credential), strconv.Quote(node.SNI))
		}
		fmt.Fprintf(&config, "    udp: false\n    network: ws\n    ws-opts:\n      path: %s\n      headers:\n        Host: %s\n",
			strconv.Quote(node.Path), strconv.Quote(node.Host))
	}
	fmt.Fprintf(&config, "proxy-groups:\n  - name: %s\n    type: select\n    proxies:\n", selectorName)
	for _, name := range names {
		fmt.Fprintf(&config, "      - %s\n", strconv.Quote(name))
	}
	fmt.Fprintf(&config, "rules:\n  - MATCH,%s\n", selectorName)
	return config.String()
}

func SingBox(nodes []WSNode) (string, error) {
	names := profileNames(nodes)
	outbounds := make([]map[string]any, 0, len(nodes)+1)
	for i, node := range nodes {
		outbound := map[string]any{
			"type":            node.Protocol,
			"tag":             names[i],
			"server":          node.Server,
			"server_port":     node.Port,
			"network":         "tcp",
			"domain_resolver": "system-dns",
			"tls":             map[string]any{"enabled": true, "server_name": node.SNI},
			"transport": map[string]any{
				"type": "ws", "path": node.Path, "headers": map[string]string{"Host": node.Host},
			},
		}
		if node.Protocol == "vless" {
			outbound["uuid"] = node.Credential
		} else {
			outbound["password"] = node.Credential
		}
		outbounds = append(outbounds, outbound)
	}
	final := selectorName
	if len(names) == 1 {
		final = names[0]
	} else {
		outbounds = append(outbounds, map[string]any{"type": "selector", "tag": final, "outbounds": names})
	}
	profile := map[string]any{
		"dns": map[string]any{
			"servers": []map[string]string{{"type": "local", "tag": "system-dns"}},
			"final":   "system-dns",
		},
		"inbounds": []map[string]any{{
			"type":             "mixed",
			"tag":              "local-proxy",
			"listen":           "127.0.0.1",
			"listen_port":      2080,
			"set_system_proxy": false,
		}},
		"outbounds": outbounds,
		"route":     map[string]string{"final": final},
	}
	encoded, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return "", err
	}
	return string(encoded) + "\n", nil
}

func profileNames(nodes []WSNode) []string {
	used := map[string]bool{
		strings.ToUpper(selectorName): true, "DIRECT": true, "REJECT": true,
		"REJECT-DROP": true, "GLOBAL": true, "COMPATIBLE": true, "PASS": true,
		"LOCAL-PROXY": true, "SYSTEM-DNS": true,
	}
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		base := node.Name
		if base == "" {
			base = strings.ToUpper(node.Protocol) + " · " + node.Server
		}
		name := base
		for suffix := 2; used[strings.ToUpper(name)]; suffix++ {
			name = base + " (" + strconv.Itoa(suffix) + ")"
		}
		used[strings.ToUpper(name)] = true
		names = append(names, name)
	}
	return names
}
