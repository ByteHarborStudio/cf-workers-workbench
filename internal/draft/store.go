// Package draft stores local Worker source drafts, never API credentials.
package draft

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const MaxSource = 512 << 10
const nodeSourcePrefix = "// CF Workers Workbench node v1\n"

var namePattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,55}[a-z0-9])?$")
var idPattern = regexp.MustCompile("^[a-f0-9]{32}$")

type Draft struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Source            string `json:"source"`
	CompatibilityDate string `json:"compatibility_date"`
	Revision          int64  `json:"revision"`
	SHA256            string `json:"sha256"`
	Updated           string `json:"updated"`
}
type Summary struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	CompatibilityDate string `json:"compatibility_date"`
	Revision          int64  `json:"revision"`
	SHA256            string `json:"sha256"`
	Updated           string `json:"updated"`
	IsNode            bool   `json:"is_node"`
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA busy_timeout=3000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL",
		"CREATE TABLE IF NOT EXISTS drafts(id TEXT PRIMARY KEY, name TEXT NOT NULL, source TEXT NOT NULL, compatibility_date TEXT NOT NULL, revision INTEGER NOT NULL, sha256 TEXT NOT NULL, updated TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS removed_node_drafts(id TEXT PRIMARY KEY)",
	} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{db: db}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func Validate(name, source, date string) error {
	if !namePattern.MatchString(name) {
		return errors.New("项目名称须为小写字母、数字和连字符，长度 1–57，首尾不能是连字符")
	}
	if len(source) == 0 || len(source) > MaxSource || !utf8.ValidString(source) || strings.ContainsRune(source, 0) || strings.TrimSpace(source) == "" {
		return errors.New("请输入有效的 UTF-8 JavaScript 源码，大小不超过 512 KiB")
	}
	d, err := time.Parse("2006-01-02", date)
	if err != nil || d.Format("2006-01-02") != date || date < "2021-11-02" || date > time.Now().UTC().Format("2006-01-02") {
		return errors.New("兼容日期无效或晚于今天")
	}
	return nil
}
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	return s.list(ctx, false)
}

func (s *Store) ListRemovedNodes(ctx context.Context) ([]Summary, error) {
	return s.list(ctx, true)
}

func (s *Store) list(ctx context.Context, removed bool) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.id,d.name,d.compatibility_date,d.revision,d.sha256,d.updated,instr(d.source,?)=1
		FROM drafts d LEFT JOIN removed_node_drafts r ON r.id=d.id
		WHERE (r.id IS NOT NULL)=?
		ORDER BY d.updated DESC,d.id LIMIT 500`, nodeSourcePrefix, removed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Summary, 0)
	for rows.Next() {
		var v Summary
		if err = rows.Scan(&v.ID, &v.Name, &v.CompatibilityDate, &v.Revision, &v.SHA256, &v.Updated, &v.IsNode); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) Get(ctx context.Context, id string) (Draft, error) {
	var d Draft
	if !idPattern.MatchString(id) {
		return d, errors.New("无效草稿 ID")
	}
	err := s.db.QueryRowContext(ctx, `SELECT id,name,source,compatibility_date,revision,sha256,updated
		FROM drafts WHERE id=? AND NOT EXISTS (SELECT 1 FROM removed_node_drafts r WHERE r.id=drafts.id)`, id).Scan(&d.ID, &d.Name, &d.Source, &d.CompatibilityDate, &d.Revision, &d.SHA256, &d.Updated)
	if err == sql.ErrNoRows {
		return d, errors.New("未找到本地草稿")
	}
	return d, err
}

// Save uses a compare-and-swap revision so a stale window cannot silently
// overwrite edits. Source, name and date are saved only when requested.
func (s *Store) Save(ctx context.Context, id string, revision int64, name, source, date string) (Draft, error) {
	if err := Validate(name, source, date); err != nil {
		return Draft{}, err
	}
	h := sha256.Sum256([]byte(source))
	digest := hex.EncodeToString(h[:])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if id == "" {
		if revision != 0 {
			return Draft{}, errors.New("新草稿不能指定旧版本")
		}
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return Draft{}, err
		}
		id = hex.EncodeToString(b[:])
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return Draft{}, err
		}
		defer tx.Rollback()
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM drafts").Scan(&count); err != nil {
			return Draft{}, err
		}
		if count >= 500 {
			return Draft{}, errors.New("本地草稿数量达到上限")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO drafts VALUES(?,?,?,?,1,?,?)", id, name, source, date, digest, now); err != nil {
			return Draft{}, err
		}
		if err = tx.Commit(); err != nil {
			return Draft{}, err
		}
		return Draft{ID: id, Name: name, Source: source, CompatibilityDate: date, Revision: 1, SHA256: digest, Updated: now}, nil
	}
	if !idPattern.MatchString(id) || revision < 1 {
		return Draft{}, errors.New("无效草稿版本")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE drafts SET name=?,source=?,compatibility_date=?,sha256=?,updated=?,revision=revision+1
		WHERE id=? AND revision=? AND NOT EXISTS (SELECT 1 FROM removed_node_drafts r WHERE r.id=drafts.id)`, name, source, date, digest, now, id, revision)
	if err != nil {
		return Draft{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Draft{}, err
	}
	if n != 1 {
		return Draft{}, errors.New("草稿已改变，请重新打开后再保存")
	}
	return Draft{ID: id, Name: name, Source: source, CompatibilityDate: date, Revision: revision + 1, SHA256: digest, Updated: now}, nil
}
