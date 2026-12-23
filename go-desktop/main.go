package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/webhuage-debug/cf-workers-workbench/internal/storage"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

//go:embed all:frontend/dist
var assets embed.FS

type App struct{ service *workbench.Service }

func (a *App) Connect(token string) (workbench.Session, error)    { return a.service.Connect(token) }
func (a *App) Disconnect()                                        { a.service.Disconnect() }
func (a *App) SelectAccount(id string) (workbench.Session, error) { return a.service.SelectAccount(id) }
func (a *App) ListWorkers() (workbench.WorkerList, error)         { return a.service.ListWorkers() }
func (a *App) ListVersions(name string) ([]workbench.Version, error) {
	return a.service.ListVersions(name)
}
func (a *App) ListKV() (workbench.KVList, error)                  { return a.service.ListKV() }
func (a *App) Preflight(name string) (workbench.Preflight, error) { return a.service.Preflight(name) }
func (a *App) ListEvents() ([]workbench.Event, error)             { return a.service.ListEvents() }

func run() error {
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	j, err := storage.Open(filepath.Join(config, "CFWorkersWorkbench-R04-Test", "workbench.sqlite"))
	if err != nil {
		return err
	}
	defer j.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{service: workbench.NewService(ctx, workbench.NewClient(), j)}
	return wails.Run(&options.App{
		Title: "CF Workers Workbench - R04 test",
		Width: 1120, Height: 760, MinWidth: 840, MinHeight: 580,
		AssetServer: &assetserver.Options{Assets: assets},
		OnShutdown:  func(context.Context) { app.Disconnect(); cancel() },
		Bind:        []interface{}{app},
	})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Workbench startup failed:", err)
		os.Exit(1)
	}
}
