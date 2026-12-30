package recheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	_ "modernc.org/sqlite"
)

const historyLimit = 100
const statsWindow = 30

type schedule struct {
	interval, runningVersion int
	nextAt, leaseUntil       int64
	notice                   string
}

type Summary struct {
	ID          int64  `json:"id"`
	Version     int    `json:"version"`
	Trigger     string `json:"trigger"`
	StartedAt   int64  `json:"started_at"`
	EndedAt     int64  `json:"ended_at"`
	Passed      int    `json:"passed"`
	Tested      int    `json:"tested"`
	Skipped     int    `json:"skipped"`
	CloudNotice string `json:"cloud_notice,omitempty"`
}

type Result struct {
	Label      string `json:"label"`
	Endpoint   string `json:"endpoint"`
	Protocol   string `json:"protocol"`
	Stage      string `json:"stage"`
	HTTPStatus int    `json:"http_status"`
	Colo       string `json:"colo"`
	DurationMS int64  `json:"duration_ms"`
}

type Line struct {
	Result
	Samples            int   `json:"samples"`
	Successes          int   `json:"successes"`
	ConsecutiveFailure int   `json:"consecutive_failure"`
	MedianMS           int64 `json:"median_ms"`
}

type Detail struct {
	ID    int64  `json:"id"`
	Lines []Line `json:"lines"`
}

type storedRound struct {
	Summary
	Results []Result
}

type store struct{ db *sql.DB }

func openStore(path string) (*store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA busy_timeout=3000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA foreign_keys=ON",
		`CREATE TABLE IF NOT EXISTS recheck_schedule (id INTEGER PRIMARY KEY CHECK (id = 1),
			interval_minutes INTEGER NOT NULL, next_at INTEGER NOT NULL, lease_until INTEGER NOT NULL,
			run_id INTEGER NOT NULL, running_version INTEGER NOT NULL, notice TEXT NOT NULL)`,
		"INSERT OR IGNORE INTO recheck_schedule VALUES (1, 0, 0, 0, 0, 0, '')",
		`CREATE TABLE IF NOT EXISTS recheck_rounds (id INTEGER PRIMARY KEY AUTOINCREMENT, version INTEGER NOT NULL,
			trigger_kind TEXT NOT NULL, started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL,
			passed INTEGER NOT NULL, tested INTEGER NOT NULL, skipped INTEGER NOT NULL, results BLOB NOT NULL)`,
		"CREATE INDEX IF NOT EXISTS recheck_rounds_version ON recheck_rounds(version, id DESC)",
		`CREATE TABLE IF NOT EXISTS recheck_cloud (round_id INTEGER PRIMARY KEY REFERENCES recheck_rounds(id) ON DELETE CASCADE,
			notice TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS recheck_download_state (id INTEGER PRIMARY KEY CHECK (id = 1),
			run_id INTEGER NOT NULL, lease_until INTEGER NOT NULL)`,
		"INSERT OR IGNORE INTO recheck_download_state VALUES (1, 0, 0)",
		`CREATE TABLE IF NOT EXISTS recheck_downloads (id INTEGER PRIMARY KEY AUTOINCREMENT, record BLOB NOT NULL)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return &store{db}, nil
}

func (s *store) schedule(ctx context.Context) (schedule, error) {
	var state schedule
	err := s.db.QueryRowContext(ctx, `SELECT interval_minutes, next_at, lease_until, running_version, notice
		FROM recheck_schedule WHERE id = 1`).Scan(&state.interval, &state.nextAt, &state.leaseUntil, &state.runningVersion, &state.notice)
	return state, err
}

func (s *store) configure(ctx context.Context, minutes int, now time.Time) error {
	var next int64
	if minutes != 0 {
		next = now.Add(time.Duration(minutes) * time.Minute).UnixMilli()
	}
	_, err := s.db.ExecContext(ctx, "UPDATE recheck_schedule SET interval_minutes = ?, next_at = ? WHERE id = 1", minutes, next)
	return err
}

func (s *store) claim(ctx context.Context, now time.Time, version int, manual bool) (int64, error) {
	var runID int64
	err := s.db.QueryRowContext(ctx, `UPDATE recheck_schedule SET run_id = run_id + 1, lease_until = ?,
		running_version = ?, notice = '' WHERE id = 1 AND lease_until <= ?
		AND (? OR (interval_minutes > 0 AND next_at <= ?))
		AND NOT EXISTS (SELECT 1 FROM recheck_download_state WHERE lease_until > ?) RETURNING run_id`,
		now.Add(runLease).UnixMilli(), version, now.UnixMilli(), manual, now.UnixMilli(), now.UnixMilli()).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return runID, err
}

func (s *store) finish(ctx context.Context, runID int64, now time.Time, record *storedRound, notice string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	claim, err := tx.ExecContext(ctx, `UPDATE recheck_schedule SET lease_until = 0, running_version = 0, notice = ?,
		next_at = CASE WHEN interval_minutes = 0 THEN 0 ELSE ? + interval_minutes * 60000 END
		WHERE id = 1 AND run_id = ? AND lease_until <> 0`, notice, now.UnixMilli(), runID)
	if err != nil {
		return err
	}
	affected, err := claim.RowsAffected()
	if err != nil || affected == 0 {
		return err
	}
	if record != nil {
		payload, err := json.Marshal(record.Results)
		if err != nil {
			return err
		}
		insert, err := tx.ExecContext(ctx, `INSERT INTO recheck_rounds (version, trigger_kind, started_at, ended_at, passed, tested, skipped, results)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, record.Version, record.Trigger, record.StartedAt, record.EndedAt,
			record.Passed, record.Tested, record.Skipped, payload)
		if err != nil {
			return err
		}
		if record.CloudNotice != "" {
			id, err := insert.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO recheck_cloud (round_id, notice) VALUES (?, ?)", id, record.CloudNotice); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM recheck_rounds WHERE id <
			(SELECT id FROM recheck_rounds ORDER BY id DESC LIMIT 1 OFFSET ?)`, historyLimit-1)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *store) summaries(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.version, r.trigger_kind, r.started_at, r.ended_at, r.passed, r.tested, r.skipped, COALESCE(c.notice, '')
		FROM recheck_rounds AS r LEFT JOIN recheck_cloud AS c ON c.round_id = r.id ORDER BY r.id DESC LIMIT ?`, historyLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	history := []Summary{}
	for rows.Next() {
		var item Summary
		if err := rows.Scan(&item.ID, &item.Version, &item.Trigger, &item.StartedAt, &item.EndedAt,
			&item.Passed, &item.Tested, &item.Skipped, &item.CloudNotice); err != nil {
			return nil, err
		}
		history = append(history, item)
	}
	return history, rows.Err()
}

func (s *store) detail(ctx context.Context, id int64) (Detail, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT results FROM recheck_rounds
		WHERE version = (SELECT version FROM recheck_rounds WHERE id = ?) AND id <= ?
		ORDER BY id DESC LIMIT ?`, id, id, statsWindow)
	if err != nil {
		return Detail{}, err
	}
	defer rows.Close()
	var rounds [][]Result
	for rows.Next() {
		var payload []byte
		var results []Result
		if err := rows.Scan(&payload); err != nil {
			return Detail{}, err
		}
		if err := json.Unmarshal(payload, &results); err != nil {
			return Detail{}, err
		}
		rounds = append(rounds, results)
	}
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	if len(rounds) == 0 {
		return Detail{}, sql.ErrNoRows
	}
	detail := Detail{ID: id, Lines: make([]Line, len(rounds[0]))}
	for i, result := range rounds[0] {
		line := Line{Result: result}
		var delays []int64
		for _, round := range rounds {
			if i >= len(round) || round[i].Stage == "unsupported" {
				continue
			}
			line.Samples++
			if round[i].Stage == "passed" {
				delays = append(delays, round[i].DurationMS)
			} else if len(delays) == 0 {
				line.ConsecutiveFailure++
			}
		}
		line.Successes = len(delays)
		if len(delays) != 0 {
			slices.Sort(delays)
			line.MedianMS = (delays[(len(delays)-1)/2] + delays[len(delays)/2]) / 2
		}
		detail.Lines[i] = line
	}
	return detail, nil
}
