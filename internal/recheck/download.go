package recheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/webhuage-debug/cf-workers-workbench/internal/linecheck"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
	"github.com/webhuage-debug/cf-workers-workbench/internal/subscription"
)

const downloadHistoryLimit = 30
const downloadLease = time.Minute

type downloadMeasure func(context.Context, nodeprofile.WSNode, url.URL) linecheck.DownloadReport

type DownloadTarget struct {
	Position int    `json:"position"`
	Label    string `json:"label"`
	Endpoint string `json:"endpoint"`
	Protocol string `json:"protocol"`
}

type DownloadRecord struct {
	ID        int64  `json:"id"`
	Version   int    `json:"version"`
	Source    string `json:"source"`
	StartedAt int64  `json:"started_at"`
	DownloadTarget
	linecheck.DownloadReport
}

type DownloadState struct {
	Running   bool             `json:"running"`
	CanCancel bool             `json:"can_cancel"`
	Notice    string           `json:"notice"`
	Targets   []DownloadTarget `json:"targets"`
	History   []DownloadRecord `json:"history"`
}

func (m *Monitor) StartDownload(version, position int, rawURL string) error {
	address, err := linecheck.ParseDownloadURL(rawURL)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return errors.New("线路复测已关闭")
	}
	current, targets, err := m.source()
	if err != nil {
		return err
	}
	if current != version || position < 0 || position >= len(targets) || targets[position].Profile == nil {
		return errors.New("当前订阅或所选线路已变化，请重新选择")
	}
	if m.downloadCancel != nil {
		return errors.New("已有持续下载测速正在进行")
	}
	started := time.Now()
	runID, err := m.store.claimDownload(m.ctx, started)
	if err != nil {
		return errors.New("无法启动持续下载测速")
	}
	if runID == 0 {
		return errors.New("已有线路复测或持续下载测速正在进行")
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.downloadCancel = cancel
	m.downloadNotice = ""
	entry := targets[position]
	record := DownloadRecord{Version: version, Source: address.Host, StartedAt: started.UnixMilli(), DownloadTarget: downloadTarget(position, entry)}
	m.work.Add(1)
	go m.runDownload(ctx, cancel, runID, *entry.Profile, address, record)
	return nil
}

func (m *Monitor) CancelDownload() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.downloadCancel == nil {
		return errors.New("当前窗口没有正在运行的持续下载测速")
	}
	m.downloadCancel()
	return nil
}

func (m *Monitor) runDownload(ctx context.Context, cancel context.CancelFunc, runID int64, profile nodeprofile.WSNode, address url.URL, record DownloadRecord) {
	defer m.work.Done()
	defer cancel()
	record.DownloadReport = m.downloadProbe(ctx, profile, address)
	write, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	err := m.store.finishDownload(write, runID, record)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.downloadCancel = nil
	if err != nil {
		m.downloadNotice = "持续下载测速结果未能保存。"
		_, _ = m.store.db.ExecContext(write, "UPDATE recheck_download_state SET lease_until = 0 WHERE id = 1 AND run_id = ?", runID)
	}
}

func (m *Monitor) downloadState(targets []subscription.RecheckTarget) (DownloadState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := DownloadState{Targets: []DownloadTarget{}, Notice: m.downloadNotice, CanCancel: m.downloadCancel != nil}
	for position, target := range targets {
		if target.Profile != nil {
			state.Targets = append(state.Targets, downloadTarget(position, target))
		}
	}
	var lease int64
	err := m.store.db.QueryRowContext(m.ctx, "SELECT lease_until FROM recheck_download_state WHERE id = 1").Scan(&lease)
	if err != nil {
		return DownloadState{}, err
	}
	state.Running = lease > time.Now().UnixMilli() || state.CanCancel
	state.History, err = m.store.downloadHistory(m.ctx)
	return state, err
}

func downloadTarget(position int, entry subscription.RecheckTarget) DownloadTarget {
	return DownloadTarget{Position: position, Label: entry.Label, Endpoint: entry.Endpoint, Protocol: entry.Protocol}
}

func (s *store) claimDownload(ctx context.Context, now time.Time) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `UPDATE recheck_download_state SET run_id = run_id + 1, lease_until = ?
		WHERE id = 1 AND lease_until <= ? AND NOT EXISTS (SELECT 1 FROM recheck_schedule WHERE lease_until > ?)
		RETURNING run_id`, now.Add(downloadLease).UnixMilli(), now.UnixMilli(), now.UnixMilli()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *store) finishDownload(ctx context.Context, id int64, record DownloadRecord) error {
	jsonRecord, err := json.Marshal(record)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE recheck_download_state SET lease_until = 0 WHERE id = 1 AND run_id = ? AND lease_until <> 0", id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return errors.New("download lease no longer owned")
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO recheck_downloads (record) VALUES (?)", jsonRecord); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recheck_downloads WHERE id < (SELECT id FROM recheck_downloads ORDER BY id DESC LIMIT 1 OFFSET ?)", downloadHistoryLimit-1); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) downloadHistory(ctx context.Context) ([]DownloadRecord, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, record FROM recheck_downloads ORDER BY id DESC LIMIT ?", downloadHistoryLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	history := []DownloadRecord{}
	for rows.Next() {
		var id int64
		var payload []byte
		if err := rows.Scan(&id, &payload); err != nil {
			return nil, err
		}
		var item DownloadRecord
		if err := json.Unmarshal(payload, &item); err != nil {
			return nil, err
		}
		item.ID = id
		history = append(history, item)
	}
	return history, rows.Err()
}
