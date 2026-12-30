package recheck

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

func TestMonitorKeepsHistoryAcrossRestartAndPreventsDuplicateRuns(t *testing.T) {
	dir := t.TempDir()
	sub, err := subscription.Open(filepath.Join(dir, "subscription.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Close)
	const link = "trojan://sample-credential@first.example:443?type=ws&security=tls#sample-credential"
	const unsupported = "trojan://example@second.example:443?security=tls#Unsupported"
	publish := func(input string) int {
		t.Helper()
		preview, err := sub.Inspect(input)
		if err != nil {
			t.Fatal(err)
		}
		state, err := sub.Publish(input, preview.Digest)
		if err != nil {
			t.Fatal(err)
		}
		return state.Version
	}
	version := publish(link + "\n" + unsupported)
	started, proceed := make(chan struct{}, 8), make(chan struct{}, 8)
	var count atomic.Int64
	probe := func(ctx context.Context, _ nodeprofile.WSNode) linecheck.PinnedResult {
		n := count.Add(1)
		started <- struct{}{}
		select {
		case <-proceed:
		case <-ctx.Done():
		}
		if n == 1 {
			return linecheck.PinnedResult{HTTPStatus: 204, DurationMS: 81}
		}
		return linecheck.PinnedResult{Stage: "relay", DurationMS: 55}
	}
	open := func() *Monitor {
		t.Helper()
		m, err := openMonitor(context.Background(), filepath.Join(dir, "recheck.sqlite"), sub.RecheckTargets, probe,
			func() AfterScheduled {
				return func(_ context.Context, testedVersion int, passing []int) string {
					if testedVersion != version || len(passing) != 0 {
						t.Error("the cloud hook did not receive the tested version and passing positions")
					}
					return "本轮没有通过线路。"
				}
			})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		return m
	}
	m, other := open(), open()
	if err := m.Configure(15); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, started)
	if err := other.Start(); err == nil {
		t.Fatal("a second desktop instance acquired the same run lease")
	}
	if status, err := other.Status(); err != nil || !status.Running || status.RunningVersion != version || status.Eligible != 1 {
		t.Fatalf("another instance cannot observe the active round: %+v, %v", status, err)
	}
	proceed <- struct{}{}
	first := waitForRounds(t, m, 1).History[0]
	if first.Passed != 1 || first.Tested != 1 || first.Skipped != 1 || first.CloudNotice != "" {
		t.Fatalf("unexpected first round: %+v", first)
	}
	m.Close()
	other.Close()
	m = open()
	status, err := m.Status()
	if err != nil || len(status.History) != 1 || status.Interval != 15 || status.NextAt <= time.Now().UnixMilli() {
		t.Fatalf("history or schedule did not survive restart: %+v, %v", status, err)
	}
	if err := m.start("scheduled", time.Now()); err != nil || count.Load() != 1 {
		t.Fatal("scheduled run started before its due time")
	}
	if status, err := m.Status(); err != nil || status.Running {
		t.Fatal("scheduled run was claimed before its due time")
	}
	if err := m.store.configure(m.ctx, 15, time.Now().Add(-16*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := m.start("scheduled", time.Now()); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, started)
	proceed <- struct{}{}
	second := waitForRounds(t, m, 2).History[0]
	if second.Trigger != "scheduled" || second.Passed != 0 || second.CloudNotice != "本轮没有通过线路。" {
		t.Fatalf("due scheduled run was not recorded: %+v", second)
	}
	if err := m.Configure(0); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, started)
	proceed <- struct{}{}
	third := waitForRounds(t, m, 3).History[0]
	detail, err := m.Detail(third.ID)
	if err != nil {
		t.Fatal(err)
	}
	line := detail.Lines[0]
	if line.Samples != 3 || line.Successes != 1 || line.MedianMS != 81 || line.ConsecutiveFailure != 2 || strings.Contains(line.Label, "sample-credential") {
		t.Fatalf("incorrect statistics or unsafe label: %+v", line)
	}
	if detail.Lines[1].Samples != 0 || detail.Lines[1].Stage != "unsupported" {
		t.Fatalf("unsupported line counted as a failure: %+v", detail.Lines[1])
	}
	if old, err := m.Detail(first.ID); err != nil || old.Lines[0].Samples != 1 || old.Lines[0].Successes != 1 {
		t.Fatal("older historical view included later results")
	}
	newVersion := publish(strings.Replace(link, "first.example", "third.example", 1))
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, started)
	proceed <- struct{}{}
	last := waitForRounds(t, m, 4)
	if last.Interval != 0 || last.NextAt != 0 || last.History[0].Version != newVersion {
		t.Fatalf("version change or stop was not respected: %+v", last)
	}
	if next, err := m.Detail(last.History[0].ID); err != nil || next.Lines[0].Samples != 1 {
		t.Fatal("different subscription versions were pooled")
	}
}

func waitForProbe(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not start")
	}
}

func waitForRounds(t *testing.T, m *Monitor, count int) Status {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		status, err := m.Status()
		if err != nil {
			t.Fatal(err)
		}
		if !status.Running && len(status.History) == count {
			return status
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("did not observe %d completed rounds", count)
	return Status{}
}
