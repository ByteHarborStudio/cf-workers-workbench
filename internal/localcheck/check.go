// Package localcheck performs a real local workerd health test without cloud
// credentials, cloud mutations, or bundled development runtimes.
package localcheck

import (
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
	"strings"
	"time"
)

type Result struct {
	Passed     bool   `json:"passed"`
	HTTPStatus int    `json:"http_status"`
	Matched    bool   `json:"matched"`
	DurationMS int64  `json:"duration_ms"`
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
	status, returned, err := runWorker(ctx, exe, source)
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

func runWorker(ctx context.Context, exe, source string) (int, []byte, error) {
	dir, err := os.MkdirTemp("", "workbench-local-*")
	if err != nil {
		return 0, nil, errors.New("无法创建临时检查目录")
	}
	defer os.RemoveAll(dir)
	if err = os.WriteFile(filepath.Join(dir, "worker.js"), []byte(source), 0600); err != nil {
		return 0, nil, err
	}
	cfg, _ := json.Marshal(map[string]any{"name": "workbench-local-check", "main": "worker.js", "compatibility_date": "2026-12-01", "no_bundle": true})
	if err = os.WriteFile(filepath.Join(dir, "wrangler.json"), cfg, 0600); err != nil {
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
	cmd := exec.CommandContext(runCtx, exe, "serve", "--socket-addr", "http="+addr, "wrangler.json")
	cmd.Dir = dir
	// Do not inherit API tokens, credentials or proxy settings into workerd.
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR"), "TEMP=" + dir, "TMP=" + dir, "PATH=" + filepath.Dir(exe), "HOME=" + dir}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	hideWindow(cmd)
	if err = cmd.Start(); err != nil {
		return 0, nil, errors.New("无法启动 workerd，请检查文件是否兼容本机系统")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}()
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for runCtx.Err() == nil {
		req, e := http.NewRequestWithContext(runCtx, http.MethodGet, "http://"+addr+"/health", nil)
		if e != nil {
			return 0, nil, e
		}
		resp, e := client.Do(req)
		if e == nil {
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
		case e = <-done:
			// Put the completion signal back for the deferred cleanup.
			done <- e
			return 0, nil, fmt.Errorf("workerd 提前退出：%v", e)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, nil, errors.New("本地 Worker 检查超时或取消")
}
