package storage

import (
	"database/sql"
	"github.com/webhuage-debug/cf-workers-workbench/internal/workbench"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
)

type Journal struct{ db *sql.DB }

func Open(path string) (*Journal, error) {
	if path != ":memory:" {
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return nil, e
		}
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA busy_timeout=3000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "CREATE TABLE IF NOT EXISTS activity(id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, account TEXT NOT NULL, project TEXT NOT NULL, kind TEXT NOT NULL, status TEXT NOT NULL)", "CREATE INDEX IF NOT EXISTS activity_scope ON activity(account,id)"} {
		if _, e = db.Exec(q); e != nil {
			db.Close()
			return nil, e
		}
	}
	return &Journal{db: db}, nil
}
func (j *Journal) Record(account, project, kind, status string) error {
	_, e := j.db.Exec("INSERT INTO activity(account,project,kind,status) VALUES(?,?,?,?)", account, project, kind, status)
	return e
}
func (j *Journal) List(account string) ([]workbench.Event, error) {
	rows, e := j.db.Query("SELECT id,at,project,kind,status FROM activity WHERE account=? ORDER BY id DESC LIMIT 100", account)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]workbench.Event, 0)
	for rows.Next() {
		var v workbench.Event
		if e = rows.Scan(&v.ID, &v.At, &v.Project, &v.Kind, &v.Status); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (j *Journal) Close() error { return j.db.Close() }
