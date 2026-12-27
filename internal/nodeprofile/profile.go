package nodeprofile

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const VLESSPath = "/vless"
const TrojanPath = "/trojan"

//go:embed worker.mjs
var template string

func New() (key, source string, err error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", "", err
	}
	return id.String(), workerSource(id), nil
}

func workerSource(id uuid.UUID) string {
	vless := sha256.Sum256(id[:])
	trojanKey := sha256.Sum224([]byte(id.String()))
	trojan := sha256.Sum256([]byte(hex.EncodeToString(trojanKey[:])))
	source := strings.ReplaceAll(template, "\r\n", "\n")
	return strings.NewReplacer(
		"__NODE_VLESS_SHA256__", hex.EncodeToString(vless[:]), "__NODE_VLESS_PATH__", VLESSPath,
		"__NODE_TROJAN_SHA256__", hex.EncodeToString(trojan[:]), "__NODE_TROJAN_PATH__", TrojanPath,
	).Replace(source)
}

// Format produces a client configuration for an active HTTPS Worker.
// The UUID is a client credential. Only its verifier belongs in Worker source.
func Format(format, endpoint, key, source, label string) (string, error) {
	trimmed := strings.TrimSpace(key)
	id, err := uuid.Parse(trimmed)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || !strings.EqualFold(id.String(), trimmed) || workerSource(id) != source {
		return "", errors.New("节点 UUID 与已发布的节点源码不匹配")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.HasSuffix(u.Hostname(), ".workers.dev") || u.Port() != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("节点需要已启用的 workers.dev HTTPS 地址")
	}
	host := u.Hostname()
	switch format {
	case "vless", "trojan":
		query := url.Values{"security": {"tls"}, "sni": {host}, "type": {"ws"}, "host": {host}}
		if format == "vless" {
			query.Set("encryption", "none")
			query.Set("path", VLESSPath)
		} else {
			query.Set("path", TrojanPath)
		}
		link := url.URL{Scheme: format, User: url.User(id.String()), Host: net.JoinHostPort(host, "443"), RawQuery: query.Encode(), Fragment: label + "-" + format}
		return link.String(), nil
	case "mihomo":
		return fmt.Sprintf(mihomoProfile, strconv.Quote(label+"-vless"), strconv.Quote(label+"-trojan"), host, id.String(), VLESSPath, TrojanPath), nil
	case "sing-box-vless":
		return singBoxProfile("vless", host, "uuid", id.String(), VLESSPath)
	case "sing-box-trojan":
		return singBoxProfile("trojan", host, "password", id.String(), TrojanPath)
	default:
		return "", errors.New("不支持的节点配置格式")
	}
}

func singBoxProfile(protocol, host, credentialName, credential, path string) (string, error) {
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
		"outbounds": []map[string]any{{
			"type":            protocol,
			"tag":             "workers-node",
			"server":          host,
			"server_port":     443,
			"network":         "tcp",
			"domain_resolver": "system-dns",
			credentialName:    credential,
			"tls":             map[string]any{"enabled": true, "server_name": host},
			"transport": map[string]any{
				"type": "ws", "path": path, "headers": map[string]string{"Host": host},
			},
		}},
		"route": map[string]string{"final": "workers-node"},
	}
	encoded, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return "", err
	}
	return string(encoded) + "\n", nil
}

const mihomoProfile = `mixed-port: 7890
allow-lan: false
bind-address: 127.0.0.1
mode: rule
proxies:
  - name: %[1]s
    type: vless
    server: %[3]s
    port: 443
    uuid: %[4]s
    tls: true
    servername: %[3]s
    udp: false
    network: ws
    ws-opts:
      path: %[5]s
      headers:
        Host: %[3]s
  - name: %[2]s
    type: trojan
    server: %[3]s
    port: 443
    password: %[4]s
    sni: %[3]s
    udp: false
    network: ws
    ws-opts:
      path: %[6]s
      headers:
        Host: %[3]s
proxy-groups:
  - name: Workers
    type: select
    proxies:
      - %[1]s
      - %[2]s
rules:
  - MATCH,Workers
`
