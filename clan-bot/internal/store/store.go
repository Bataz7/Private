// Package store is the SQLite persistence layer of the clan bot.
//
// All Discord IDs are stored as INTEGER (snowflakes fit in int64). Hot lookups
// (which clan a user belongs to, guild settings) are cached in memory and kept
// in sync by every write that goes through this package.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/disgoorg/snowflake/v2"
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

type memberKey struct {
	guild snowflake.ID
	user  snowflake.ID
}

// Store wraps the database handle and the in-memory caches.
type Store struct {
	db  *sql.DB
	loc *time.Location

	mu        sync.RWMutex
	clanOf    map[memberKey]int64
	settings  map[snowflake.ID]Settings
	clanCache map[int64]Clan
}

// Open opens (and migrates) the SQLite database at path.
func Open(path string, loc *time.Location) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)

	if loc == nil {
		loc = time.UTC
	}
	s := &Store{
		db:        db,
		loc:       loc,
		clanOf:    make(map[memberKey]int64),
		settings:  make(map[snowflake.ID]Settings),
		clanCache: make(map[int64]Clan),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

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

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func now() int64 { return time.Now().Unix() }
