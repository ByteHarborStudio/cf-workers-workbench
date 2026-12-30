package nodeprofile

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

const VLESSPath = "/vless"
const TrojanPath = "/trojan"
const SourcePrefix = "// CF Workers Workbench node v1\n"
const ProbePath = "/__workbench_probe"
const ProbeHeader = "X-Workbench-Probe"
const ProbeAuthHeader = "X-Workbench-Probe-Key"
const ProbeVersion = "1"
const probeModuleMarker = "// Workers Workbench native probe v1"

//go:embed worker.mjs
var template string

//go:embed probe.mjs
var probeTemplate string

func New() (key, source string, err error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", "", err
	}
	return id.String(), sourceWithProbe(id), nil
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
	return formatEndpoint(format, endpoint, key, source, label, false)
}

// FormatForVerifiedDomain is for a custom hostname already verified by the caller.
func FormatForVerifiedDomain(format, endpoint, key, source, label string) (string, error) {
	return formatEndpoint(format, endpoint, key, source, label, true)
}

func formatEndpoint(format, endpoint, key, source, label string, custom bool) (string, error) {
	id, err := VerifyKey(key, source)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Host != u.Hostname() ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		(!custom && !strings.HasSuffix(u.Hostname(), ".workers.dev")) {
		return "", errors.New("节点需要已核对的 HTTPS 地址")
	}
	host := u.Hostname()
	vless := WSNode{label + "-vless", "vless", host, 443, id.String(), host, host, VLESSPath}
	trojan := WSNode{label + "-trojan", "trojan", host, 443, id.String(), host, host, TrojanPath}
	switch format {
	case "vless":
		return vless.Link(), nil
	case "trojan":
		return trojan.Link(), nil
	case "mihomo":
		return Mihomo([]WSNode{vless, trojan}), nil
	case "sing-box-vless":
		vless.Name = "workers-node"
		return SingBox([]WSNode{vless})
	case "sing-box-trojan":
		trojan.Name = "workers-node"
		return SingBox([]WSNode{trojan})
	default:
		return "", errors.New("不支持的节点配置格式")
	}
}

func VerifyKey(key, source string) (uuid.UUID, error) {
	trimmed := strings.TrimSpace(key)
	id, err := uuid.Parse(trimmed)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || !strings.EqualFold(id.String(), trimmed) ||
		(workerSource(id) != source && sourceWithProbe(id) != source) {
		return uuid.Nil, errors.New("节点 UUID 与已发布的节点源码不匹配")
	}
	return id, nil
}

func HasNativeProbe(source string) bool {
	return strings.Contains(source, "\n"+probeModuleMarker+"\n")
}

func AddNativeProbe(key, source string) (string, error) {
	id, err := VerifyKey(key, source)
	if err != nil {
		return "", err
	}
	return sourceWithProbe(id), nil
}

func sourceWithProbe(id uuid.UUID) string {
	proxy := strings.Replace(workerSource(id), "\nexport default {", "\nconst proxyHandler = {", 1)
	probe := strings.ReplaceAll(probeTemplate, "\r\n", "\n")
	probe = strings.NewReplacer(
		"__PROBE_PATH__", ProbePath, "__PROBE_AUTH_HEADER__", ProbeAuthHeader,
		"__PROBE_HEADER__", ProbeHeader, "__PROBE_VERSION__", ProbeVersion,
	).Replace(probe)
	return strings.TrimRight(proxy, "\n") + "\n\n" + probe
}
