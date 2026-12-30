package main

import (
	"net/url"
	"testing"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

func TestLivePreferredApplicationAndRestore(t *testing.T) {
	first := nodeprofile.WSNode{Name: "test", Server: "104.25.72.20", SNI: "example.com", Host: "example.com", Port: 443, Protocol: "trojan", Path: "/example", Credential: "synthetic"}
	runner := &liveNodeTest{nodes: []nodeprofile.WSNode{first, first}, original: []string{first.Server, first.Server}}
	runner.reset()
	app := &App{liveTest: runner}
	winner := "172.66.47.46"
	if app.ApplyLivePreferredIP(0, winner) == nil {
		t.Fatal("accepted unverified candidate")
	}
	runner.preferred = &liveIPPreference{Node: 0, Results: []linecheck.PreferredIPResult{{IP: winner, Stable: true}}}
	if app.ApplyLivePreferredIP(1, winner) == nil {
		t.Fatal("candidate applied to a different node")
	}
	if err := app.ApplyLivePreferredIP(0, winner); err != nil {
		t.Fatal(err)
	}
	expected := first
	expected.Server = winner
	if runner.nodes[0] != expected || runner.nodes[1] != first || runner.view.Rows[0].IP != winner || runner.view.Rows[0].State != "ready" {
		t.Fatalf("unexpected applied nodes or state")
	}
	link, err := app.LiveNodeLink(0)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Hostname() != winner || parsed.Query().Get("sni") != first.SNI || parsed.Query().Get("path") != first.Path {
		t.Fatal("node link did not retain the original TLS and route parameters")
	}
	runner.preferred.Running = true
	if app.RestoreLiveNodeIP(0) == nil || app.StartLiveNodeTest() == nil {
		t.Fatal("allowed a conflicting action during measurement")
	}
	runner.preferred.Running = false
	if err := app.RestoreLiveNodeIP(0); err != nil {
		t.Fatal(err)
	}
	if runner.nodes[0] != first || runner.view.Rows[0].IP != first.Server {
		t.Fatal("original node did not restore")
	}
}
