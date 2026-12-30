package subscription

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Open prepares the persistent store in the application's private data directory.
// It starts the loopback listener on the first Status or publication request.
func Open(path string) (*Service, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, errors.New("无法创建订阅数据目录")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, errors.New("无法打开本机订阅数据库")
	}
	if err = file.Close(); err != nil {
		return nil, errors.New("无法打开本机订阅数据库")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, errors.New("无法打开本机订阅数据库")
	}
	db.SetMaxOpenConns(1)
	for _, query := range []string{
		"PRAGMA busy_timeout=3000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=FULL",
		`CREATE TABLE IF NOT EXISTS subscription (
			id INTEGER PRIMARY KEY CHECK (id = 1), generation INTEGER NOT NULL, next_version INTEGER NOT NULL,
			current_version INTEGER NOT NULL, current_links TEXT NOT NULL,
			previous_version INTEGER NOT NULL, previous_links TEXT NOT NULL
		)`,
		"INSERT OR IGNORE INTO subscription VALUES (1, 0, 0, 0, '', 0, '')",
	} {
		if _, err := db.Exec(query); err != nil {
			_ = db.Close()
			return nil, errors.New("无法初始化本机订阅数据库")
		}
	}
	return &Service{db: db}, nil
}

// Refresh and commit run under the service mutex. The stored generation also
// guards against a second desktop process committing from the same baseline.
func (s *Service) refresh() error {
	if s.db == nil || s.closed {
		return nil
	}
	var generation, next, currentVersion, previousVersion int
	var currentLinks, previousLinks string
	err := s.db.QueryRow(`SELECT generation, next_version, current_version, current_links,
		previous_version, previous_links FROM subscription WHERE id = 1`).
		Scan(&generation, &next, &currentVersion, &currentLinks, &previousVersion, &previousLinks)
	if err != nil {
		return errors.New("无法读取本机订阅")
	}
	if s.generation == generation {
		return nil
	}
	current, err := restoreRevision(currentVersion, currentLinks)
	if err != nil {
		return err
	}
	previous, err := restoreRevision(previousVersion, previousLinks)
	if err != nil {
		return err
	}
	s.current, s.previous, s.nextVersion, s.generation = current, previous, next, generation
	return nil
}

func restoreRevision(version int, links string) (revision, error) {
	if version == 0 && links == "" {
		return revision{}, nil
	}
	entries, _, err := parse(links)
	if err != nil || version < 1 {
		return revision{}, errors.New("保存的本机订阅版本无法读取")
	}
	rev, err := buildRevision(entries)
	rev.version = version
	return rev, err
}

func (s *Service) commit(current, previous revision, nextVersion int) error {
	if s.db != nil {
		result, err := s.db.Exec(`UPDATE subscription SET generation = generation + 1, next_version = ?,
			current_version = ?, current_links = ?, previous_version = ?, previous_links = ?
			WHERE id = 1 AND generation = ?`, nextVersion,
			current.version, strings.TrimSuffix(linkText(current.entries), "\n"),
			previous.version, strings.TrimSuffix(linkText(previous.entries), "\n"), s.generation)
		if err != nil {
			return errors.New("无法保存本机订阅，继续使用上次发布的版本")
		}
		count, err := result.RowsAffected()
		if err != nil || count != 1 {
			return errors.New("本机订阅已由另一个工作台更新，请重新预览")
		}
	}
	s.current, s.previous, s.nextVersion = current, previous, nextVersion
	s.generation++
	return nil
}
