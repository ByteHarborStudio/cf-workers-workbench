package subscription

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestAutoPublisherKeepsAddressAndOnlyPublishesPassingNodes(t *testing.T) {
	ctx := context.Background()
	var service Service
	t.Cleanup(service.Close)
	input := websocketVLESS + "\n" + trojan + "\n" + websocketTrojan
	preview, err := service.Inspect(input)
	if err != nil {
		t.Fatal(err)
	}
	local, err := service.Publish(input, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	cloud := newAutoFixture(t)
	var auto AutoPublisher
	if err := auto.Enable(ctx, cloud.remote, 1); err != nil {
		t.Fatal(err)
	}
	plan := auto.Plan(&service)
	if plan == nil {
		t.Fatal("enabled target did not create a plan")
	}
	if notice := plan(ctx, local.Version, nil); !strings.Contains(notice, "没有通过线路") || len(cloud.snapshot().writes) != 0 {
		t.Fatalf("empty selection contacted the cloud: %s", notice)
	}
	if notice := plan(ctx, local.Version, []int{2}); !strings.Contains(notice, "已自动发布 1 条") {
		t.Fatalf("automatic publish failed: %s", notice)
	}
	snapshot := cloud.snapshot()
	profiles := snapshot.writes[0].Profiles
	body, err := base64.StdEncoding.DecodeString(profiles.Base64)
	if err != nil || string(body) != websocketTrojan+"\n" || profiles.Count != 1 ||
		!strings.Contains(profiles.Mihomo, "second.example") || !strings.Contains(profiles.SingBox, "second.example") {
		t.Fatal("the published formats did not contain exactly the passing node")
	}
	if got := auto.State(); !got.Enabled || got.Cloud.Revision != 2 || got.Cloud.URL != cloud.remote.origin+"/subscription/"+snapshot.status.Key {
		t.Fatalf("cloud revision or address was not retained: %+v", got)
	}
	if notice := plan(ctx, local.Version, []int{2}); !strings.Contains(notice, "一致") || len(cloud.snapshot().writes) != 1 {
		t.Fatalf("same passing selection triggered another write: %s", notice)
	}
	if notice := plan(ctx, local.Version, []int{1}); !strings.Contains(notice, "不匹配") || len(cloud.snapshot().writes) != 1 {
		t.Fatal("an untestable node reached publication")
	}
	if notice := plan(ctx, local.Version+1, []int{0}); !strings.Contains(notice, "本机订阅版本") || len(cloud.snapshot().writes) != 1 {
		t.Fatal("a plan for a stale local version wrote to the cloud")
	}
	cloud.setMode("reject")
	if notice := plan(ctx, local.Version, []int{0}); !strings.Contains(notice, "上次发布的版本仍可用") ||
		cloud.snapshot().status.Revision != 2 || !auto.State().Enabled {
		t.Fatalf("a confirmed rejection did not preserve the current version: %s", notice)
	}
	cloud.setMode("")
	auto.Disable()
	if err := auto.Enable(ctx, cloud.remote, 2); err != nil {
		t.Fatal(err)
	}
	if notice := plan(ctx, local.Version, []int{0}); !strings.Contains(notice, "未执行") || len(cloud.snapshot().writes) != 1 {
		t.Fatal("a round from a prior authorization wrote through the new configuration")
	}
	cloud.changeExternally()
	if notice := auto.Plan(&service)(ctx, local.Version, []int{0}); !strings.Contains(notice, "已暂停") ||
		auto.State().Enabled || len(cloud.snapshot().writes) != 1 {
		t.Fatal("an external change was overwritten")
	}
}

func TestAutoPublisherPausesIfTheWriteCannotBeReconciled(t *testing.T) {
	ctx := context.Background()
	var service Service
	t.Cleanup(service.Close)
	preview, err := service.Inspect(websocketVLESS)
	if err != nil {
		t.Fatal(err)
	}
	local, err := service.Publish(websocketVLESS, preview.Digest)
	if err != nil {
		t.Fatal(err)
	}
	cloud := newAutoFixture(t)
	var auto AutoPublisher
	if err := auto.Enable(ctx, cloud.remote, 1); err != nil {
		t.Fatal(err)
	}
	plan := auto.Plan(&service)
	cloud.setMode("unconfirmed")
	notice := plan(ctx, local.Version, []int{0})
	state := auto.State()
	if state.Enabled || state.Running || state.Cloud.Revision != 1 || !strings.Contains(notice, "结果待核对") {
		t.Fatalf("uncertain cloud update was treated as confirmed: %s, %+v", notice, state)
	}
	if len(cloud.snapshot().writes) != 1 || auto.Plan(&service) != nil {
		t.Fatal("uncertain publish was retried or stayed armed")
	}
}

type autoFixture struct {
	remote *Remote
	mu     sync.Mutex
	status remoteStatus
	writes []remoteAction
	mode   string
}

func newAutoFixture(t *testing.T) *autoFixture {
	t.Helper()
	secret := strings.Repeat("b", 64)
	f := &autoFixture{status: remoteStatus{
		Protocol: "cfworkbench-subscription-v1", Revision: 1, Count: 3, PublishedAt: "2026-12-29T12:00:00Z",
		Profiles: true, Key: strings.Repeat("a", 64), RequestID: strings.Repeat("1", 32),
	}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path != remoteAdminPath || r.Header.Get("Authorization") != "Bearer "+secret {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			var action remoteAction
			if json.NewDecoder(r.Body).Decode(&action) != nil || action.Operation != "publish" || action.Profiles == nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if action.Expected != f.status.Revision {
				w.WriteHeader(http.StatusConflict)
				return
			}
			if f.mode == "reject" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.writes = append(f.writes, action)
			f.status.Revision++
			f.status.RequestID, f.status.Count = action.RequestID, action.Profiles.Count
		}
		if f.mode == "unconfirmed" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(f.status)
	}))
	t.Cleanup(server.Close)
	f.remote = &Remote{origin: server.URL, secret: secret, client: server.Client()}
	return f
}

func (f *autoFixture) setMode(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
}

func (f *autoFixture) changeExternally() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.Revision++
}

func (f *autoFixture) snapshot() struct {
	status remoteStatus
	writes []remoteAction
} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return struct {
		status remoteStatus
		writes []remoteAction
	}{f.status, append([]remoteAction(nil), f.writes...)}
}
