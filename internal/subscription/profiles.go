package subscription

import (
	"cmp"
	"errors"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

// WebSocketNodes returns the existing translated profiles for a local test.
func WebSocketNodes(input string) ([]nodeprofile.WSNode, error) {
	entries, _, err := parse(input)
	if err != nil {
		return nil, err
	}
	nodes, unsupported := profileNodes(entries)
	if len(unsupported) > 0 {
		return nil, errors.New("实测只支持通过 TLS 连接的 WebSocket 节点")
	}
	return nodes, nil
}

// Other transports and query parameters stay in the original v2rayN links.
// A translated profile requires every entry to be representable.
func websocketNode(u *url.URL, port int, name string) *nodeprofile.WSNode {
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || u.Path != "" || query.Get("type") != "ws" || query.Get("security") != "tls" {
		return nil
	}
	for key, values := range query {
		if len(values) != 1 {
			return nil
		}
		switch key {
		case "type", "security", "sni", "host", "path":
		case "encryption":
			if u.Scheme != "vless" || values[0] != "none" {
				return nil
			}
		default:
			return nil
		}
	}
	sni := cmp.Or(query.Get("sni"), u.Hostname())
	host := cmp.Or(query.Get("host"), u.Hostname())
	path := cmp.Or(query.Get("path"), "/")
	credential := u.User.Username()
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") ||
		strings.ContainsFunc(sni, unicode.IsSpace) || strings.ContainsFunc(host, unicode.IsSpace) {
		return nil
	}
	for _, value := range []string{sni, host, path, credential, name} {
		if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return nil
		}
	}
	if u.Scheme == "vless" {
		id, err := uuid.Parse(credential)
		if err != nil {
			return nil
		}
		credential = id.String()
	}
	return &nodeprofile.WSNode{
		Name: name, Protocol: u.Scheme, Server: u.Hostname(), Port: port,
		Credential: credential, SNI: sni, Host: host, Path: path,
	}
}

func profileNodes(entries []entry) ([]nodeprofile.WSNode, []int) {
	nodes := make([]nodeprofile.WSNode, 0, len(entries))
	unsupported := []int{}
	for _, item := range entries {
		if item.ws == nil {
			unsupported = append(unsupported, item.line)
		} else {
			nodes = append(nodes, *item.ws)
		}
	}
	return nodes, unsupported
}
