package release

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// A separate SQLite lock database permits committing the intent before an
// outbound request while holding an OS-managed cross-process lock. Crashes
// release the lock but retain the intent in the main database.
type SQLiteStore struct {
	db, lock *sql.DB
	scope    Scope
}

func Open(path string, scope Scope) (*SQLiteStore, error) {
	if path == "" || path == ":memory:" || !accountID.MatchString(scope.Account) || !isolatedName.MatchString(scope.Worker) {
		return nil, errors.New("release store requires an isolated on-disk scope")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	l, err := sql.Open("sqlite", path+".lockdb")
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &SQLiteStore{db: db, lock: l, scope: scope}
	db.SetMaxOpenConns(1)
	l.SetMaxOpenConns(1)
	fail := func(e error) (*SQLiteStore, error) { s.Close(); return nil, e }
	for _, q := range []string{"PRAGMA busy_timeout=3000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "CREATE TABLE IF NOT EXISTS state(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL)", "CREATE TABLE IF NOT EXISTS events(seq INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, event TEXT NOT NULL)"} {
		if _, err = db.Exec(q); err != nil {
			return fail(err)
		}
	}
	if _, err = l.Exec("PRAGMA busy_timeout=1000"); err != nil {
		return fail(err)
	}
	if _, err = l.Exec("CREATE TABLE IF NOT EXISTS operation_lock(id INTEGER PRIMARY KEY)"); err != nil {
		return fail(err)
	}
	init, _ := json.Marshal(State{Scope: scope, Known: []Version{}})
	if _, err = db.Exec("INSERT OR IGNORE INTO state(id,body) VALUES(1,?)", init); err != nil {
		return fail(err)
	}
	if _, err = s.Load(context.Background()); err != nil {
		return fail(err)
	}
	return s, nil
}
func (s *SQLiteStore) Lock(ctx context.Context) (func(), error) {
	conn, err := s.lock.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		conn.Close()
		return nil, errors.New("release store busy")
	}
	return func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK"); _ = conn.Close() }, nil
}
func (s *SQLiteStore) Load(ctx context.Context) (State, error) {
	var st State
	var body []byte
	if err := s.db.QueryRowContext(ctx, "SELECT body FROM state WHERE id=1").Scan(&body); err != nil {
		return st, err
	}
	if err := json.Unmarshal(body, &st); err != nil {
		return st, err
	}
	if st.Scope != s.scope {
		return st, errors.New("release database is bound to another account or worker")
	}
	return st, nil
}
func (s *SQLiteStore) Save(ctx context.Context, st State, event string) error {
	if st.Scope != s.scope {
		return errors.New("release store scope mismatch")
	}
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE state SET body=? WHERE id=1", body); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO events(event) VALUES(?)", event); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SQLiteStore) Close() error { return errors.Join(s.db.Close(), s.lock.Close()) }
