package main

import (
	"errors"

	"github.com/webhuage-debug/cf-workers-workbench/internal/cfshape"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
)

type rememberedCredential struct {
	Token   string `json:"token"`
	Account string `json:"account,omitempty"`
}

type credentialStore interface {
	load() (rememberedCredential, error)
	save(rememberedCredential) error
	remove() error
}

type accountConnection struct {
	Session   *workbench.Session `json:"session,omitempty"`
	Available bool               `json:"available"`
	Saved     bool               `json:"saved"`
	Notice    string             `json:"notice,omitempty"`
}

func (a *App) RestoreRememberedAccount() (accountConnection, error) {
	done, err := a.begin()
	if err != nil {
		return accountConnection{}, err
	}
	defer done()
	result := accountConnection{Available: a.credentials != nil}
	if a.credentials == nil {
		return result, nil
	}
	saved, err := a.credentials.load()
	if err != nil {
		result.Saved = true // Leave the clear action accessible for unreadable entries.
		result.Notice = "无法读取系统凭据，可以手动连接 Cloudflare。"
		return result, nil
	}
	if saved.Token == "" {
		return result, nil
	}
	result.Saved = true
	session, err := a.service.Connect(saved.Token)
	if err != nil {
		result.Notice = "自动连接失败 " + err.Error()
		if errors.Is(err, cfshape.ErrTokenInactive) {
			result.Notice = "已保存的 API Token 已失效，请重新授权。"
		}
		return result, nil
	}
	if saved.Account != "" && (session.Account == nil || session.Account.ID != saved.Account) {
		if selected, err := a.service.SelectAccount(saved.Account); err == nil {
			session = selected
		}
	}
	a.rememberedToken = saved.Token
	result.Session = &session
	return result, nil
}

func (a *App) ConnectWithRememberOption(token string, remember bool) (accountConnection, error) {
	done, err := a.begin()
	if err != nil {
		return accountConnection{}, err
	}
	defer done()
	a.rememberedToken = ""
	session, err := a.service.Connect(token)
	if err != nil {
		return accountConnection{}, err
	}
	result := accountConnection{Session: &session, Available: a.credentials != nil}
	if a.credentials == nil {
		return result, nil
	}
	if !remember {
		if err := a.credentials.remove(); err != nil {
			result.Saved = true
			result.Notice = "已连接。系统凭据未能清除，请重试。"
		}
		return result, nil
	}
	saved := rememberedCredential{Token: token}
	if session.Account != nil {
		saved.Account = session.Account.ID
	}
	if err := a.credentials.save(saved); err != nil {
		result.Notice = "已连接。系统凭据保存失败，下次可手动授权。"
		previous, readErr := a.credentials.load()
		result.Saved = readErr != nil || previous.Token != ""
		return result, nil
	}
	a.rememberedToken = token
	result.Saved = true
	return result, nil
}

func (a *App) ClearRememberedAccount() error {
	done, err := a.begin()
	if err != nil {
		return err
	}
	defer done()
	return a.clearRememberedAccount()
}

func (a *App) clearRememberedAccount() error {
	a.rememberedToken = ""
	if a.credentials != nil {
		return a.credentials.remove()
	}
	return nil
}

func (a *App) rememberSelectedAccount(id string) string {
	if a.credentials == nil || a.rememberedToken == "" {
		return ""
	}
	saved, err := a.credentials.load()
	if err != nil {
		return "账户已切换，下次启动时的账户选择未能保存。"
	}
	if saved.Token != a.rememberedToken || saved.Account == id {
		return ""
	}
	saved.Account = id
	if err := a.credentials.save(saved); err != nil {
		return "账户已切换，下次启动时的账户选择未能保存。"
	}
	return ""
}
