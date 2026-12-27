// Package localcheck performs a real local workerd health test without cloud
// credentials, cloud mutations, or bundled development runtimes.
package localcheck

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// SmokeCompatibilityDate is used for the built-in tests, which need only basic
// Worker APIs and must also work with a locally installed older runtime.
const SmokeCompatibilityDate = "2025-01-01"

var unsupportedDate = regexp.MustCompile(`newest date supported by this server binary is "(\d{4}-\d{2}-\d{2})"`)

type workerdStderr struct{ prefix bytes.Buffer }

func (log *workerdStderr) Write(p []byte) (int, error) {
	const limit = 4096
	n := min(len(p), limit-log.prefix.Len())
	_, _ = log.prefix.Write(p[:n])
	return len(p), nil
}

type Result struct {
	Passed     bool   `json:"passed"`
	HTTPStatus int    `json:"http_status"`
	Matched    bool   `json:"matched"`
	DurationMS int64  `json:"duration_ms"`
	Runtime    string `json:"runtime"`
}
type Preview struct {
	HTTPStatus int    `json:"http_status"`
	Body       string `json:"body"`
	DurationMS int64  `json:"duration_ms"`
	Truncated  bool   `json:"truncated"`
	Runtime    string `json:"runtime"`
}

// Resolve requires an explicitly selected official workerd executable, or one
// already installed on PATH. Never downloads anything or executes shell text.
func Resolve(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		var err error
		path, err = exec.LookPath("workerd")
		if err != nil {
			return "", errors.New("未找到 workerd，请选择已安装的官方 workerd 可执行文件")
		}
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("请选择 workerd 的绝对路径")
	}
	base := strings.ToLower(filepath.Base(path))
	if base != "workerd.exe" && base != "workerd" {
		return "", errors.New("请选择 workerd 可执行文件")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("workerd 文件不存在或不可读")
	}
	return path, nil
}

func Run(ctx context.Context, path string) (Result, error) {
	start := time.Now()
	exe, err := Resolve(path)
	if err != nil {
		return Result{}, err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return Result{}, err
	}
	marker := hex.EncodeToString(id[:])
	body, _ := json.Marshal(map[string]any{"ok": true, "marker": marker})
	source := "export default {async fetch(r){return new URL(r.url).pathname==='/health'?Response.json(" + string(body) + "):new Response('Not found',{status:404});}}"
	result := Result{Runtime: filepath.Base(exe)}
	status, returned, err := runWorker(ctx, exe, source, SmokeCompatibilityDate, "/health")
	result.DurationMS = time.Since(start).Milliseconds()
	result.HTTPStatus = status
	var response struct {
		OK     bool
		Marker string
	}
	result.Matched = json.Unmarshal(returned, &response) == nil && response.OK && response.Marker == marker
	result.Passed = err == nil && status == http.StatusOK && result.Matched
	if err != nil {
		return result, err
	}
	if !result.Passed {
		return result, errors.New("本地 Worker 健康响应未匹配本次检查")
	}
	return result, nil
}

// PreviewSource executes a saved single-module draft and requests a local route.
// The child inherits no account token or proxy environment. User code itself
// may still make outbound requests, so the UI explains that before execution.
func PreviewSource(ctx context.Context, path, source, date, route string) (Preview, error) {
	start := time.Now()
	exe, err := Resolve(path)
	if err != nil {
		return Preview{}, err
	}
	if len(source) == 0 || len(source) > 512<<10 {
		return Preview{}, errors.New("源码大小无效")
	}
	if _, err = time.Parse("2006-01-02", date); err != nil {
		return Preview{}, errors.New("兼容日期无效")
	}
	if !strings.HasPrefix(route, "/") {
		return Preview{}, errors.New("本地请求路径无效")
	}
	status, body, err := runWorker(ctx, exe, source, date, route)
	result := Preview{HTTPStatus: status, DurationMS: time.Since(start).Milliseconds(), Runtime: filepath.Base(exe)}
	if len(body) > 4096 {
		body = body[:4096]
		result.Truncated = true
	}
	result.Body = strings.ToValidUTF8(string(body), "�")
	return result, err
}

func runWorker(ctx context.Context, exe, source, date, route string) (int, []byte, error) {
	dir, err := os.MkdirTemp("", "workbench-local-*")
	if err != nil {
		return 0, nil, errors.New("无法创建临时检查目录")
	}
	defer os.RemoveAll(dir)
	if err = os.WriteFile(filepath.Join(dir, "worker.js"), []byte(source), 0600); err != nil {
		return 0, nil, err
	}
	const config = `using Workerd = import "/workerd/workerd.capnp";

const preview :Workerd.Config = (
  services = [(name = "preview", worker = (
    compatibilityDate = %q,
    modules = [(name = "worker.js", esModule = embed "worker.js")],
  ))],
  sockets = [(name = "http", address = "127.0.0.1:0", http = (), service = "preview")],
);
`
	if err = os.WriteFile(filepath.Join(dir, "config.capnp"), []byte(fmt.Sprintf(config, date)), 0600); err != nil {
		return 0, nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, errors.New("无法分配本地检查端口")
	}
	addr := l.Addr().String()
	l.Close()
	runCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, exe, "serve", "--socket-addr", "http="+addr, "config.capnp")
	cmd.Dir = dir
	// Do not inherit API tokens, credentials or proxy settings into workerd.
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR"), "TEMP=" + dir, "TMP=" + dir, "PATH=" + filepath.Dir(exe), "HOME=" + dir}
	cmd.Stdout = io.Discard
	var stderr workerdStderr
	cmd.Stderr = &stderr
	hideWindow(cmd)
	if err = cmd.Start(); err != nil {
		return 0, nil, errors.New("无法启动 workerd，请检查文件是否兼容本机系统")
	}
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(done)
	}()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}()
	exitDiagnostic := func() error {
		if match := unsupportedDate.FindStringSubmatch(stderr.prefix.String()); len(match) == 2 {
			return fmt.Errorf("当前 workerd 最高支持兼容日期 %s。请更新运行器或调整草稿的兼容日期", match[1])
		}
		return fmt.Errorf("workerd 提前退出，请检查兼容日期和源码语法：%v", exitErr)
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for runCtx.Err() == nil {
		// Check readiness using TCP; request the user script exactly once.
		conn, e := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if e == nil {
			conn.Close()
			req, e := http.NewRequestWithContext(runCtx, http.MethodGet, "http://"+addr+route, nil)
			if e != nil {
				return 0, nil, e
			}
			resp, e := client.Do(req)
			if e != nil {
				// workerd can briefly open the port before rejecting its configuration.
				select {
				case <-done:
					return 0, nil, exitDiagnostic()
				case <-runCtx.Done():
				case <-time.After(500 * time.Millisecond):
				}
				return 0, nil, errors.New("Worker 未在时限内返回 HTTP 响应")
			}
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 65537))
			resp.Body.Close()
			if readErr != nil || len(data) > 65536 {
				return resp.StatusCode, nil, errors.New("本地 Worker 响应不完整或过大")
			}
			return resp.StatusCode, data, nil
		}
		select {
		case <-runCtx.Done():
			return 0, nil, errors.New("本地 Worker 检查超时或取消")
		case <-done:
			return 0, nil, exitDiagnostic()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, nil, errors.New("本地 Worker 检查超时或取消")
}
