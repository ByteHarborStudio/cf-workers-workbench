package publish

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
)

type Store struct{ db, lock *sql.DB }

func Open(path string) (*Store, error) {
	if path == "" || path == ":memory:" {
		return nil, errors.New("publish requires persistent isolated database")
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	lock, e := sql.Open("sqlite", path+".lockdb")
	if e != nil {
		db.Close()
		return nil, e
	}
	s := &Store{db, lock}
	db.SetMaxOpenConns(1)
	lock.SetMaxOpenConns(1)
	fail := func(e error) (*Store, error) { s.Close(); return nil, e }
	for _, q := range []string{"PRAGMA busy_timeout=3000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "CREATE TABLE IF NOT EXISTS release_state (account TEXT NOT NULL,draft TEXT NOT NULL,body TEXT NOT NULL,PRIMARY KEY(account,draft))", "CREATE TABLE IF NOT EXISTS release_event (id INTEGER PRIMARY KEY AUTOINCREMENT,account TEXT NOT NULL,draft TEXT NOT NULL,at TEXT DEFAULT CURRENT_TIMESTAMP,event TEXT NOT NULL)", "CREATE INDEX IF NOT EXISTS release_event_scope ON release_event(account,id)"} {
		if _, e = db.Exec(q); e != nil {
			return fail(e)
		}
	}
	if _, e = lock.Exec("PRAGMA busy_timeout=1000"); e != nil {
		return fail(e)
	}
	if _, e = lock.Exec("CREATE TABLE IF NOT EXISTS operation_lock(id INTEGER PRIMARY KEY)"); e != nil {
		return fail(e)
	}
	return s, nil
}
func (s *Store) Close() error { return errors.Join(s.db.Close(), s.lock.Close()) }

// Only non-secret, account-scoped recorded transitions are surfaced. Never
// return another account's records, source, token, or internal HTTP errors.
type Event struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	DraftID string `json:"draft_id"`
	Event   string `json:"event"`
}

func (s *Store) Events(ctx context.Context, account string) ([]Event, error) {
	if !accountRE.MatchString(account) {
		return nil, errors.New("invalid release scope")
	}
	rows, e := s.db.QueryContext(ctx, "SELECT id,at,draft,event FROM release_event WHERE account=? ORDER BY id DESC LIMIT 100", account)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := make([]Event, 0)
	for rows.Next() {
		var event Event
		if e = rows.Scan(&event.ID, &event.At, &event.DraftID, &event.Event); e != nil {
			return nil, e
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
func (s *Store) withLock(ctx context.Context, fn func() error) error {
	conn, e := s.lock.Conn(ctx)
	if e != nil {
		return e
	}
	defer conn.Close()
	if _, e = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		return errors.New("another release operation is running")
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	return fn()
}
func (s *Store) Load(ctx context.Context, account, draft string) (State, error) {
	st := State{Account: account, DraftID: draft, Versions: []Version{}}
	if !accountRE.MatchString(account) || !draftRE.MatchString(draft) {
		return st, errors.New("invalid release scope")
	}
	var b []byte
	e := s.db.QueryRowContext(ctx, "SELECT body FROM release_state WHERE account=? AND draft=?", account, draft).Scan(&b)
	if e == sql.ErrNoRows {
		return st, nil
	}
	if e != nil {
		return st, e
	}
	if e = json.Unmarshal(b, &st); e != nil {
		return st, e
	}
	if st.Account != account || st.DraftID != draft {
		return st, errors.New("persisted release scope mismatch")
	}
	if st.Worker != "" && !workerRE.MatchString(st.Worker) {
		return st, errors.New("invalid persisted Worker scope")
	}
	return st, nil
}

// LocalWorkers lists saved Worker names for the selected account.
func (s *Store) LocalWorkers(ctx context.Context, account string) (map[string]string, error) {
	if !accountRE.MatchString(account) {
		return nil, errors.New("invalid release account")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT draft,body FROM release_state WHERE account=?", account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workers := make(map[string]string)
	for rows.Next() {
		var id string
		var body []byte
		if err := rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		var state State
		if json.Unmarshal(body, &state) == nil && state.Account == account && state.DraftID == id && workerRE.MatchString(state.Worker) {
			workers[id] = state.Worker
		}
	}
	return workers, rows.Err()
}
func (s *Store) save(ctx context.Context, st State, event string) error {
	if !accountRE.MatchString(st.Account) || !draftRE.MatchString(st.DraftID) {
		return errors.New("invalid release scope")
	}
	b, e := json.Marshal(st)
	if e != nil {
		return e
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "INSERT INTO release_state(account,draft,body) VALUES(?,?,?) ON CONFLICT(account,draft) DO UPDATE SET body=excluded.body", st.Account, st.DraftID, b); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO release_event(account,draft,event) VALUES(?,?,?)", st.Account, st.DraftID, event); e != nil {
		return e
	}
	return tx.Commit()
}
