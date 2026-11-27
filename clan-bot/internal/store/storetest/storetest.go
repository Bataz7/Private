// Package storetest runs tests against every available database backend.
//
// SQLite always runs. MySQL runs when TEST_MYSQL_URL is set, e.g.
//
//	TEST_MYSQL_URL=mysql://root:secret@127.0.0.1:3306/ go test ./...
//
// Every test gets its own throwaway MySQL database, dropped when the test ends.
package storetest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"clanbot/internal/store"
)

// Backend creates fresh, empty databases of one kind.
type Backend struct {
	Name string
	// NewURL creates an empty database for the test and returns its DATABASE_URL.
	NewURL func(t testing.TB) string
}

// Backends lists the backends available in this environment.
func Backends() []Backend {
	out := []Backend{{Name: "sqlite", NewURL: func(t testing.TB) string {
		return "sqlite:" + filepath.Join(t.TempDir(), "test.db")
	}}}
	if raw := os.Getenv("TEST_MYSQL_URL"); raw != "" {
		out = append(out, Backend{Name: "mysql", NewURL: func(t testing.TB) string { return newMySQLDatabase(t, raw) }})
	}
	return out
}

// Open opens a store on a fresh database of the backend.
func Open(t testing.TB, b Backend, loc *time.Location) *store.Store {
	t.Helper()
	s, err := store.Open(b.NewURL(t), loc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Each runs fn once per backend as a subtest.
func Each(t *testing.T, fn func(t *testing.T, b Backend)) {
	for _, b := range Backends() {
		t.Run(b.Name, func(t *testing.T) { fn(t, b) })
	}
}

func newMySQLDatabase(t testing.TB, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("TEST_MYSQL_URL: %v", err)
	}
	cfg := mysql.NewConfig()
	cfg.User = u.User.Username()
	cfg.Passwd, _ = u.User.Password()
	cfg.Net = "tcp"
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	cfg.Addr = net.JoinHostPort(u.Hostname(), port)
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	admin := sql.OpenDB(connector)
	t.Cleanup(func() { _ = admin.Close() })

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "clanbot_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE DATABASE " + name + " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci"); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE " + name) })
	u.Path = "/" + name
	return u.String()
}
