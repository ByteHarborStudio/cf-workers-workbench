package subscription

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const (
	maxInput = 256 << 10
	maxLinks = 200
)

type Node struct {
	Label    string `json:"label"`
	Endpoint string `json:"endpoint"`
	Protocol string `json:"protocol"`
}

type Preview struct {
	Digest           string `json:"digest"`
	Count            int    `json:"count"`
	Duplicates       int    `json:"duplicates"`
	Changed          bool   `json:"changed"`
	Added            []Node `json:"added"`
	Removed          []Node `json:"removed"`
	UnsupportedLines []int  `json:"unsupported_lines"`
}

type State struct {
	URL             string `json:"url"`
	MihomoURL       string `json:"mihomo_url"`
	SingBoxURL      string `json:"sing_box_url"`
	Count           int    `json:"count"`
	Version         int    `json:"version"`
	PreviousVersion int    `json:"previous_version"`
}

type entry struct {
	link string
	node Node
	line int
	ws   *nodeprofile.WSNode
}

type revision struct {
	version int
	entries []entry
	payload string
	mihomo  string
	singBox string
}

// Service owns one subscription for the lifetime of the desktop process.
type Service struct {
	mu                sync.Mutex
	server            *http.Server
	address, path     string
	current, previous revision
	nextVersion       int
	closed            bool
}

func (s *Service) Inspect(input string) (Preview, error) {
	entries, duplicates, err := parse(input)
	if err != nil {
		return Preview{}, err
	}
	_, unsupported := profileNodes(entries)
	s.mu.Lock()
	defer s.mu.Unlock()
	return Preview{
		Digest: fingerprint(s.current.version, entries), Count: len(entries), Duplicates: duplicates,
		Changed: linkText(entries) != linkText(s.current.entries),
		Added:   difference(entries, s.current.entries), Removed: difference(s.current.entries, entries),
		UnsupportedLines: unsupported,
	}, nil
}

func (s *Service) Publish(input, digest string) (State, error) {
	entries, _, err := parse(input)
	if err != nil {
		return State{}, err
	}
	next := revision{entries: entries, payload: base64.StdEncoding.EncodeToString([]byte(linkText(entries)))}
	if nodes, unsupported := profileNodes(entries); len(unsupported) == 0 {
		next.mihomo = nodeprofile.Mihomo(nodes)
		next.singBox, err = nodeprofile.SingBox(nodes)
		if err != nil {
			return State{}, errors.New("无法生成 sing-box 配置")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("本机订阅已关闭")
	}
	if digest != fingerprint(s.current.version, entries) {
		return State{}, errors.New("草稿或订阅版本已改变，请重新预览")
	}
	if linkText(entries) == linkText(s.current.entries) {
		return State{}, errors.New("草稿与当前发布的订阅相同")
	}
	if s.server == nil {
		if err := s.start(); err != nil {
			return State{}, err
		}
	}
	s.nextVersion++
	next.version = s.nextVersion
	s.previous = s.current
	s.current = next
	return s.state(), nil
}

func (s *Service) Rollback() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.previous.version == 0 {
		return State{}, errors.New("没有可恢复的订阅版本")
	}
	s.current, s.previous = s.previous, s.current
	return s.state(), nil
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	server := s.server
	s.current, s.previous = revision{}, revision{}
	s.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
}

func (s *Service) state() State {
	state := State{
		URL: "http://" + s.address + s.path, Count: len(s.current.entries),
		Version: s.current.version, PreviousVersion: s.previous.version,
	}
	if s.current.mihomo != "" {
		state.MihomoURL = state.URL + "/mihomo.yaml"
		state.SingBoxURL = state.URL + "/sing-box.json"
	}
	return state
}

// start is called with the service mutex held.
func (s *Service) start() error {
	var key [24]byte
	if _, err := rand.Read(key[:]); err != nil {
		return errors.New("无法生成本机订阅地址")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("无法打开本机订阅端口")
	}
	s.address = listener.Addr().String()
	s.path = "/subscription/" + hex.EncodeToString(key[:])
	server := &http.Server{
		Handler: http.HandlerFunc(s.serveHTTP), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
		IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10,
	}
	s.server = server
	go func() { _ = server.Serve(listener) }()
	return nil
}

func (s *Service) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	valid := !s.closed && r.Host == s.address && r.URL.RawQuery == ""
	var payload, mediaType string
	switch r.URL.EscapedPath() {
	case s.path:
		payload, mediaType = s.current.payload, "text/plain; charset=utf-8"
	case s.path + "/mihomo.yaml":
		payload, mediaType = s.current.mihomo, "application/yaml; charset=utf-8"
	case s.path + "/sing-box.json":
		payload, mediaType = s.current.singBox, "application/json"
	}
	s.mu.Unlock()
	if !valid || payload == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, payload)
	}
}

func difference(entries, baseline []entry) []Node {
	known := make(map[string]struct{}, len(baseline))
	for _, item := range baseline {
		known[item.link] = struct{}{}
	}
	nodes := []Node{}
	for _, item := range entries {
		if _, exists := known[item.link]; !exists {
			nodes = append(nodes, item.node)
		}
	}
	return nodes
}

func linkText(entries []entry) string {
	var links strings.Builder
	for _, item := range entries {
		links.WriteString(item.link)
		links.WriteByte('\n')
	}
	return links.String()
}

func fingerprint(version int, entries []entry) string {
	digest := sha256.Sum256([]byte(strconv.Itoa(version) + "\n" + linkText(entries)))
	return hex.EncodeToString(digest[:])
}

func parse(input string) ([]entry, int, error) {
	if len(input) > maxInput || !utf8.ValidString(input) {
		return nil, 0, errors.New("请输入不超过 256 KiB 的 UTF-8 节点链接")
	}
	seen := make(map[string]struct{})
	var entries []entry
	duplicates := 0
	for i, raw := range strings.Split(input, "\n") {
		link := strings.TrimSpace(raw)
		if link == "" {
			continue
		}
		item, err := parseNode(link)
		if err != nil {
			return nil, 0, fmt.Errorf("第 %d 行%s", i+1, err)
		}
		if _, exists := seen[link]; exists {
			duplicates++
			continue
		}
		if len(entries) == maxLinks {
			return nil, 0, errors.New("一个订阅最多支持 200 条节点链接")
		}
		seen[link] = struct{}{}
		item.line = i + 1
		entries = append(entries, item)
	}
	if len(entries) == 0 {
		return nil, 0, errors.New("请添加至少一条节点链接")
	}
	return entries, duplicates, nil
}

func parseNode(link string) (entry, error) {
	u, err := url.Parse(link)
	if err != nil || len(link) > 4096 || strings.ContainsFunc(link, unicode.IsControl) {
		return entry{}, errors.New("包含无效的节点链接")
	}
	if u.Scheme != "vless" && u.Scheme != "trojan" {
		return entry{}, errors.New("只接受 VLESS 或 Trojan 链接")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 || u.Hostname() == "" || strings.ContainsFunc(u.Hostname(), unicode.IsSpace) || u.User == nil || u.User.Username() == "" {
		return entry{}, errors.New("缺少有效的服务器、端口或节点凭据")
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		return entry{}, errors.New("的节点凭据格式无效")
	}
	if u.Scheme == "vless" {
		if _, err := uuid.Parse(u.User.Username()); err != nil {
			return entry{}, errors.New("的 VLESS UUID 格式无效")
		}
	}
	label := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, u.Fragment))
	return entry{
		link: link, node: Node{Label: label, Endpoint: u.Host, Protocol: strings.ToUpper(u.Scheme)},
		ws: websocketNode(u, port, label),
	}, nil
}
