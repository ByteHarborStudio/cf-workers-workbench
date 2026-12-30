//go:build pages_live_qa

package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

// TestLivePagesWorkflow is opt-in and uses the desktop bindings. The account
// token comes from stdin and is never saved to the verification report.
func TestLivePagesWorkflow(t *testing.T) {
	path := os.Getenv("WORKBENCH_PAGES_QA_CONFIG")
	if path == "" {
		t.Skip("live Pages scope has not been supplied")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("live Pages configuration unavailable")
	}
	var cfg struct {
		Account, Mode, Project, CredentialFile, Report, Links string
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Report == "" {
		t.Fatal("invalid live Pages configuration")
	}
	var status struct {
		Stage, Project, Endpoint, Deployment, Error string
		Candidates, Qualified, SubscriptionNodes    int
		Formats                                     []string
	}
	write := func() {
		report, _ := json.MarshalIndent(status, "", "  ")
		_ = os.WriteFile(cfg.Report, report, 0600)
	}
	fail := func(err error) {
		status.Error = err.Error()
		write()
		t.Fatal(status.Error)
	}
	status.Stage = "connect"
	write()
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || strings.TrimSpace(input.Text()) == "" {
		fail(errors.New("local authorization was not supplied"))
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	app := &App{service: workbench.NewService(ctx, workbench.NewClient(), nil), ctx: ctx}
	defer app.pages.closeSubscription()
	defer app.service.Disconnect()
	if _, err = app.Connect(strings.TrimSpace(input.Text())); err != nil {
		fail(err)
	}
	if _, err = app.SelectAccount(cfg.Account); err != nil {
		fail(err)
	}

	done := make(chan pagesWorkflowView, 1)
	failed := make(chan error, 1)
	switch cfg.Mode {
	case "create":
		state, err := app.PreparePagesWorkflow()
		if err != nil {
			fail(err)
		}
		status.Stage, status.Project = state.Stage, state.Project
		write()
		go func() {
			view, err := app.ExecutePagesWorkflow(state.Plan, true)
			if err != nil {
				failed <- err
				return
			}
			done <- view
		}()
	case "recheck":
		credential, err := os.ReadFile(cfg.CredentialFile)
		if err != nil {
			fail(errors.New("existing test node credential unavailable"))
		}
		go func() {
			view, err := app.RecheckPagesWorkflow(cfg.Project, strings.TrimSpace(string(credential)))
			if err != nil {
				failed <- err
				return
			}
			done <- view
		}()
	default:
		fail(errors.New("unknown approved Pages test mode"))
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var end pagesWorkflowView
	update := func(view pagesWorkflowView) {
		status.Stage, status.Project, status.Endpoint = view.Stage, view.Project, view.Endpoint
		status.Deployment, status.Error = view.Deployment, view.Failure
		if view.Report != nil {
			status.Candidates = view.Report.Tested
			status.Qualified = len(view.Report.Routes)
		}
	}
wait:
	for {
		select {
		case <-ticker.C:
			if view := app.GetPagesWorkflow(); view.Stage != "" {
				update(view)
				write()
			}
		case err := <-failed:
			fail(err)
		case end = <-done:
			update(end)
			break wait
		case <-ctx.Done():
			fail(ctx.Err())
		}
	}
	write()
	if end.Failure != "" {
		fail(errors.New(end.Failure))
	}
	if end.Stage != "complete" || end.Subscription == nil {
		fail(errors.New("live Pages workflow did not publish a verified subscription"))
	}
	status.SubscriptionNodes = end.Subscription.Count
	client := &http.Client{Timeout: 5 * time.Second}
	for _, format := range []struct{ agent, kind string }{
		{"v2rayN/7", "text/plain"},
		{"Mihomo/1", "application/yaml"},
		{"sing-box/1", "application/json"},
	} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, end.Subscription.AutoURL, nil)
		req.Header.Set("User-Agent", format.agent)
		response, err := client.Do(req)
		if err != nil {
			fail(errors.New("local subscription was not reachable"))
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		if err != nil || len(body) == 0 || response.StatusCode != 200 ||
			!strings.HasPrefix(response.Header.Get("Content-Type"), format.kind) {
			fail(errors.New("local subscription did not return the expected format"))
		}
		if format.kind == "text/plain" && cfg.Links != "" {
			links, err := base64.StdEncoding.DecodeString(string(body))
			if err == nil {
				err = os.WriteFile(cfg.Links, links, 0600)
			}
			if err != nil {
				fail(errors.New("could not save the private verified test configuration"))
			}
		}
		status.Formats = append(status.Formats, format.agent)
		write()
	}
}
