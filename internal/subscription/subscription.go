package subscription

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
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
	AutoURL         string `json:"auto_url"`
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

// Service serves one local subscription. A zero-value Service keeps its versions in memory.
type Service struct {
	mu                sync.Mutex
	db                *sql.DB
	generation        int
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
	if err := s.refresh(); err != nil {
		return Preview{}, err
	}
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
	next, err := buildRevision(entries)
	if err != nil {
		return State{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("本机订阅已关闭")
	}
	if err := s.refresh(); err != nil {
		return State{}, err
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
	next.version = s.nextVersion + 1
	if err := s.commit(next, s.current, next.version); err != nil {
		return State{}, err
	}
	return s.state(), nil
}

func buildRevision(entries []entry) (revision, error) {
	rev := revision{entries: entries, payload: base64.StdEncoding.EncodeToString([]byte(linkText(entries)))}
	if nodes, unsupported := profileNodes(entries); len(unsupported) == 0 {
		rev.mihomo = nodeprofile.Mihomo(nodes)
		var err error
		rev.singBox, err = nodeprofile.SingBox(nodes)
		if err != nil {
			return revision{}, errors.New("无法生成 sing-box 配置")
		}
	}
	return rev, nil
}

func (s *Service) Rollback() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("本机订阅已关闭")
	}
	if err := s.refresh(); err != nil {
		return State{}, err
	}
	if s.previous.version == 0 {
		return State{}, errors.New("没有可恢复的订阅版本")
	}
	if s.server == nil {
		if err := s.start(); err != nil {
			return State{}, err
		}
	}
	if err := s.commit(s.previous, s.current, s.nextVersion); err != nil {
		return State{}, err
	}
	return s.state(), nil
}

func (s *Service) Status() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("本机订阅已关闭")
	}
	if err := s.refresh(); err != nil {
		return State{}, err
	}
	if s.current.version == 0 {
		return State{}, nil
	}
	if s.server == nil {
		if err := s.start(); err != nil {
			return State{}, err
		}
	}
	return s.state(), nil
}

func (s *Service) Draft(version int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.currentRevision(version)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(linkText(current.entries), "\n"), nil
}

// currentRevision is called with the service mutex held.
func (s *Service) currentRevision(version int) (revision, error) {
	if s.closed {
		return revision{}, errors.New("本机订阅已关闭")
	}
	if err := s.refresh(); err != nil {
		return revision{}, err
	}
	if version == 0 || version != s.current.version {
		return revision{}, errors.New("本机订阅版本已变化，请重新读取")
	}
	return s.current, nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	server := s.server
	db := s.db
	s.current, s.previous = revision{}, revision{}
	s.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	if db != nil {
		_ = db.Close()
	}
}

func (s *Service) state() State {
	state := State{
		URL: "http://" + s.address + s.path, Count: len(s.current.entries),
		Version: s.current.version, PreviousVersion: s.previous.version,
	}
	state.AutoURL = state.URL + "/auto"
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
	path := r.URL.EscapedPath()
	if valid && (path == s.path || strings.HasPrefix(path, s.path+"/")) {
		// Continue serving the last good in-memory version during a storage failure.
		_ = s.refresh()
	}
	if path == s.path+"/auto" {
		w.Header().Set("Vary", "User-Agent")
		path = s.path + subscriptionFormat(r.UserAgent())
	}
	switch path {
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

func subscriptionFormat(userAgent string) string {
	agent := strings.ToLower(userAgent)
	switch {
	case strings.Contains(agent, "mihomo"), strings.Contains(agent, "clash"):
		return "/mihomo.yaml"
	case strings.Contains(agent, "sing-box"), strings.Contains(agent, "singbox"), strings.Contains(agent, "sing_box"):
		return "/sing-box.json"
	default:
		return ""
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
