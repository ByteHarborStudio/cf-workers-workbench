package subscription

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const remoteAdminPath = "/v1/admin/subscription"
const maxRemoteRequest = 1_600_000

var accessKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var requestIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

var errCloudConflict = errors.New("云端订阅状态已改变，请先重新读取")
var errCloudUnconfirmed = errors.New("云端操作结果待核对，请重新读取状态")
var errCloudAuth = errors.New("请核对云端服务地址和管理密钥")

type CloudState struct {
	Revision    int    `json:"revision"`
	Count       int    `json:"count"`
	PublishedAt string `json:"published_at"`
	URL         string `json:"url"`
	AutoURL     string `json:"auto_url"`
	MihomoURL   string `json:"mihomo_url"`
	SingBoxURL  string `json:"sing_box_url"`
}

type remoteStatus struct {
	Protocol    string `json:"protocol"`
	Revision    int    `json:"revision"`
	Count       int    `json:"count"`
	PublishedAt string `json:"published_at"`
	Profiles    bool   `json:"profiles"`
	Key         string `json:"access_key"`
	RequestID   string `json:"request_id"`
}

type remoteProfiles struct {
	Count   int    `json:"count"`
	Base64  string `json:"base64"`
	Mihomo  string `json:"mihomo"`
	SingBox string `json:"sing_box"`
}

type remoteAction struct {
	Operation string          `json:"operation"`
	Expected  int             `json:"expected_revision"`
	RequestID string          `json:"request_id"`
	Profiles  *remoteProfiles `json:"profiles,omitempty"`
}

type Remote struct {
	origin string
	secret string
	client *http.Client
}

func NewRemote(origin, secret string) (*Remote, error) {
	base, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		(base.EscapedPath() != "" && base.EscapedPath() != "/") || base.RawQuery != "" ||
		base.ForceQuery || base.Fragment != "" || base.Port() != "" && base.Port() != "443" {
		return nil, errors.New("请输入订阅服务的 HTTPS 根地址")
	}
	secret = strings.TrimSpace(secret)
	if !accessKeyPattern.MatchString(secret) {
		return nil, errors.New("管理密钥应为 64 位小写十六进制字符")
	}
	origin = "https://" + strings.ToLower(strings.TrimSuffix(base.Host, ":443"))
	return &Remote{origin: origin, secret: secret, client: &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func (r *Remote) Status(ctx context.Context) (CloudState, error) {
	status, _, err := r.send(ctx, http.MethodGet, nil)
	if err != nil {
		return CloudState{}, err
	}
	return r.state(status), nil
}

func (r *Remote) Update(ctx context.Context, service *Service, operation string, expected, localVersion int) (CloudState, error) {
	action := remoteAction{Operation: operation, Expected: expected}
	if expected < 0 {
		return CloudState{}, errors.New("请先读取云端订阅状态")
	}
	switch operation {
	case "publish":
		service.mu.Lock()
		current, err := service.currentRevision(localVersion)
		service.mu.Unlock()
		if err != nil {
			return CloudState{}, err
		}
		action.Profiles = profilesFor(current)
	case "revoke", "rotate":
	default:
		return CloudState{}, errors.New("无效的云端订阅操作")
	}
	return r.perform(ctx, action)
}

func profilesFor(current revision) *remoteProfiles {
	return &remoteProfiles{Count: len(current.entries), Base64: current.payload, Mihomo: current.mihomo, SingBox: current.singBox}
}

func (r *Remote) perform(ctx context.Context, action remoteAction) (CloudState, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return CloudState{}, errors.New("无法生成发布请求标识")
	}
	action.RequestID = hex.EncodeToString(nonce[:])
	body, err := json.Marshal(action)
	if err != nil || len(body) > maxRemoteRequest {
		return CloudState{}, errors.New("云端订阅内容超出大小限制")
	}
	status, uncertain, err := r.send(ctx, http.MethodPost, body)
	if err == nil && status.RequestID == action.RequestID && status.Revision == action.Expected+1 {
		return r.state(status), nil
	}
	if err != nil && !uncertain {
		return CloudState{}, err
	}
	// A dropped response may follow a successful write. Reconcile before asking for another action.
	verified, _, err := r.send(ctx, http.MethodGet, nil)
	if err == nil && verified.RequestID == action.RequestID && verified.Revision == action.Expected+1 {
		return r.state(verified), nil
	}
	return CloudState{}, errCloudUnconfirmed
}

func (r *Remote) state(status remoteStatus) CloudState {
	state := CloudState{Revision: status.Revision, Count: status.Count, PublishedAt: status.PublishedAt}
	if status.Key != "" {
		state.URL = r.origin + "/subscription/" + status.Key
		state.AutoURL = state.URL + "/auto"
		if status.Profiles {
			state.MihomoURL = state.URL + "/mihomo.yaml"
			state.SingBoxURL = state.URL + "/sing-box.json"
		}
	}
	return state
}

func (r *Remote) send(ctx context.Context, method string, body []byte) (remoteStatus, bool, error) {
	empty := remoteStatus{}
	request, err := http.NewRequestWithContext(ctx, method, r.origin+remoteAdminPath, bytes.NewReader(body))
	if err != nil {
		return empty, false, errors.New("云端地址无效")
	}
	request.Header.Set("Authorization", "Bearer "+r.secret)
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := r.client.Do(request)
	if err != nil {
		return empty, true, errors.New("无法连接云端订阅服务")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return empty, false, errCloudAuth
	case http.StatusConflict:
		return empty, false, errCloudConflict
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return empty, false, errors.New("云端未接受此次订阅更新，上次发布的版本仍可用")
	default:
		return empty, response.StatusCode >= 500, errors.New("云端订阅服务暂不可用")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	var status remoteStatus
	if err != nil || json.Unmarshal(data, &status) != nil || !status.valid() {
		return empty, true, errors.New("无法核对云端订阅服务的响应")
	}
	return status, false, nil
}

func (s remoteStatus) valid() bool {
	if s.Protocol != "cfworkbench-subscription-v1" {
		return false
	}
	if s.Revision == 0 {
		return s.Count == 0 && s.Key == "" && s.RequestID == "" && s.PublishedAt == "" && !s.Profiles
	}
	_, dateErr := time.Parse(time.RFC3339, s.PublishedAt)
	return s.Revision > 0 && s.Count > 0 && s.Count <= maxLinks && dateErr == nil &&
		requestIDPattern.MatchString(s.RequestID) && (s.Key == "" || accessKeyPattern.MatchString(s.Key))
}
