package main

import "github.com/webhuage-debug/cf-workers-workbench/internal/recheck"

func (a *App) SubscriptionRecheckStatus() (recheck.Status, error) {
	return a.recheck.Status()
}

func (a *App) SubscriptionRecheckDetail(id int64) (recheck.Detail, error) {
	return a.recheck.Detail(id)
}

func (a *App) StartSubscriptionRecheck() error {
	return a.recheck.Start()
}

func (a *App) ConfigureSubscriptionRecheck(minutes int) error {
	return a.recheck.Configure(minutes)
}

func (a *App) StartSubscriptionDownload(version, position int, source string) error {
	return a.recheck.StartDownload(version, position, source)
}

func (a *App) CancelSubscriptionDownload() error {
	return a.recheck.CancelDownload()
}
