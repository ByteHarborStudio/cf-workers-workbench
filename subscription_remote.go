package main

import (
	"context"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/recheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

func (a *App) CloudSubscriptionStatus(origin, secret string) (subscription.CloudState, error) {
	done, err := a.begin()
	if err != nil {
		return subscription.CloudState{}, err
	}
	defer done()
	remote, err := subscription.NewRemote(origin, secret)
	if err != nil {
		return subscription.CloudState{}, err
	}
	cloud, err := remote.Status(a.appContext())
	if err == nil {
		a.autoCloud.CheckBaseline(remote, cloud)
	}
	return cloud, err
}

func (a *App) UpdateCloudSubscription(origin, secret, operation string, revision, localVersion int) (subscription.CloudState, error) {
	done, err := a.begin()
	if err != nil {
		return subscription.CloudState{}, err
	}
	defer done()
	remote, err := subscription.NewRemote(origin, secret)
	if err != nil {
		return subscription.CloudState{}, err
	}
	cloud, err := remote.Update(a.appContext(), a.subscription, operation, revision, localVersion)
	a.autoCloud.Observe(remote, cloud, err)
	return cloud, err
}

func (a *App) CloudAutoUpdateStatus() subscription.AutoState {
	return a.autoCloud.State()
}

func (a *App) EnableCloudAutoUpdate(origin, secret string, revision int) error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	remote, err := subscription.NewRemote(origin, secret)
	if err != nil {
		return err
	}
	return a.autoCloud.Enable(a.appContext(), remote, revision)
}

func (a *App) DisableCloudAutoUpdate() {
	a.autoCloud.Disable()
}

func (a *App) planSubscriptionRecheck() recheck.AfterScheduled {
	publish := a.autoCloud.Plan(a.subscription)
	if publish == nil {
		return nil
	}
	return func(ctx context.Context, version int, passing []int) string {
		if len(passing) == 0 {
			return publish(ctx, version, passing)
		}
		wait, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for wait.Err() == nil && a.autoCloud.State().Enabled {
			if done, err := a.begin(); err == nil {
				defer done()
				return publish(ctx, version, passing)
			}
			select {
			case <-wait.Done():
			case <-ticker.C:
			}
		}
		return "本轮自动更新未执行。"
	}
}
