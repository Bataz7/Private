// Package store is the database layer of the clan bot.
//
// The production backend is MySQL (or MariaDB): nothing is written to the bot machine's disk.
// SQLite is supported only when explicitly requested with a "sqlite:" URL (local development, tests).
//
// All Discord IDs are stored as BIGINT (snowflakes fit in int64). Hot lookups (which clan a user
// belongs to, guild settings, clans) are cached in memory and kept in sync by every write that goes
// through this package.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

// Errors returned to callers; the Discord layer maps them to friendly messages.
var (
	ErrNotFound        = errors.New("not found")
	ErrAlreadyInClan   = errors.New("user already in a clan")
	ErrClanFull        = errors.New("clan is full")
	ErrNameTaken       = errors.New("clan name or tag already used")
	ErrAlreadyHandled  = errors.New("already handled")
	ErrPendingExists   = errors.New("pending application exists")
	ErrLastRank        = errors.New("cannot delete the last member rank")
	ErrLeaderRank      = errors.New("leader rank cannot be changed this way")
	ErrRankLevelTaken  = errors.New("rank level already used")
	ErrTooManyRanks    = errors.New("too many ranks")
	ErrInvalidArgument = errors.New("invalid argument")
)

// Dialect is the SQL backend in use.
type Dialect int

const (
	MySQL Dialect = iota
	SQLite
)

func (d Dialect) String() string {
	if d == SQLite {
		return "sqlite"
	}
	return "mysql"
}

type memberKey struct {
	guild snowflake.ID
	user  snowflake.ID
}

// Store wraps the database handle and the in-memory caches.
type Store struct {
	db      *sql.DB
	dialect Dialect
	loc     *time.Location

	mu        sync.RWMutex
	clanOf    map[memberKey]int64
	settings  map[snowflake.ID]Settings
	clanCache map[int64]Clan
}

// Open connects to the database and applies migrations. Accepted URLs:
//
//	mysql://user:password@host:3306/dbname[?tls=true]
//	jdbc:mysql://user:password@host:3306/dbname
//	user:password@tcp(host:3306)/dbname          (go-sql-driver DSN)
//	sqlite:path/to/file.db                       (explicit opt-in, stores on local disk)
func Open(dbURL string, loc *time.Location) (*Store, error) {
	db, dialect, err := connect(strings.TrimSpace(dbURL))
	if err != nil {
		return nil, err
	}
	if loc == nil {
		loc = time.UTC
	}
	s := &Store{
		db:        db,
		dialect:   dialect,
		loc:       loc,
		clanOf:    make(map[memberKey]int64),
		settings:  make(map[snowflake.ID]Settings),
		clanCache: make(map[int64]Clan),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("cannot reach the %s database: %w", dialect, err)
	}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func connect(dbURL string) (*sql.DB, Dialect, error) {
	if dbURL == "" {
		return nil, MySQL, errors.New("DATABASE_URL is empty")
	}
	dbURL = strings.TrimPrefix(dbURL, "jdbc:")
	lower := strings.ToLower(dbURL)

	if strings.HasPrefix(lower, "sqlite:") {
		path := strings.TrimPrefix(dbURL[len("sqlite:"):], "//")
		if path == "" {
			return nil, SQLite, errors.New("sqlite: missing file path")
		}
		if dir := filepath.Dir(path); dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, SQLite, err
			}
		}
		dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate", path)
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			return nil, SQLite, err
		}
		db.SetMaxOpenConns(4)
		return db, SQLite, nil
	}

	var cfg *mysql.Config
	switch {
	case strings.HasPrefix(lower, "mysql://") || strings.HasPrefix(lower, "mariadb://"):
		u, err := url.Parse(dbURL)
		if err != nil {
			return nil, MySQL, fmt.Errorf("invalid DATABASE_URL: %w", err)
		}
		cfg = mysql.NewConfig()
		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()
		cfg.Net = "tcp"
		host, port := u.Hostname(), u.Port()
		if port == "" {
			port = "3306"
		}
		cfg.Addr = net.JoinHostPort(host, port)
		cfg.DBName = strings.TrimPrefix(u.Path, "/")
		if tls := u.Query().Get("tls"); tls != "" {
			cfg.TLSConfig = tls
		}
	case strings.Contains(dbURL, "@tcp(") || strings.Contains(dbURL, "@unix("):
		var err error
		cfg, err = mysql.ParseDSN(dbURL)
		if err != nil {
			return nil, MySQL, fmt.Errorf("invalid MySQL DSN: %w", err)
		}
	default:
		return nil, MySQL, errors.New("unsupported DATABASE_URL: use mysql://user:password@host:3306/dbname")
	}
	if cfg.DBName == "" {
		return nil, MySQL, errors.New("DATABASE_URL: database name is missing (…/dbname)")
	}
	cfg.Collation = "utf8mb4_unicode_520_ci" // full Unicode (Arabic + emoji)
	cfg.ParseTime = false
	cfg.MultiStatements = false
	cfg.ClientFoundRows = true // RowsAffected = matched rows (used for "already handled" checks)
	cfg.Timeout = 10 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, MySQL, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)
	return db, MySQL, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Dialect reports the backend in use.
func (s *Store) Dialect() Dialect { return s.dialect }

// Location is the timezone used to bucket activity into days.
func (s *Store) Location() *time.Location { return s.loc }

// Day converts a time to the day number (days since Unix epoch in the store timezone).
func (s *Store) Day(t time.Time) int64 {
	t = t.In(s.loc)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// Today returns today's day number.
func (s *Store) Today() int64 { return s.Day(time.Now()) }

// DayTime converts a day number back to the midnight time in the store timezone.
func (s *Store) DayTime(day int64) time.Time {
	u := time.Unix(day*86400, 0).UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, s.loc)
}

func (s *Store) tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// forUpdate locks selected rows inside a transaction on MySQL (SQLite transactions are already
// exclusive because they start with BEGIN IMMEDIATE).
func (s *Store) forUpdate() string {
	if s.dialect == MySQL {
		return " FOR UPDATE"
	}
	return ""
}

// upsertActivity is the dialect specific "add to the activity bucket" statement.
func (s *Store) upsertActivity() string {
	const insert = `INSERT INTO activity (guild_id, user_id, day, clan_id, messages, voice_minutes, points) VALUES (?, ?, ?, ?, ?, ?, ?)`
	if s.dialect == MySQL {
		return insert + ` ON DUPLICATE KEY UPDATE messages = messages + VALUES(messages),
			voice_minutes = voice_minutes + VALUES(voice_minutes), points = points + VALUES(points)`
	}
	return insert + ` ON CONFLICT (guild_id, user_id, day, clan_id) DO UPDATE SET messages = messages + excluded.messages,
		voice_minutes = voice_minutes + excluded.voice_minutes, points = points + excluded.points`
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func now() int64 { return time.Now().Unix() }

// clip shortens s to n runes so it fits its VARCHAR column (MySQL strict mode rejects longer values).
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
