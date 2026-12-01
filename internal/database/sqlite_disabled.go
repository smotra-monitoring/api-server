//go:build nosqlite

package database

import (
	"context"
	"database/sql"
	"errors"
)

// ErrSQLiteDisabled is returned by every SQLiteDB operation in builds with the nosqlite tag.
var ErrSQLiteDisabled = errors.New("sqlite support is not compiled in (built with -tags nosqlite)")

// SQLiteDB is a stub used when the binary is built with the nosqlite tag.
type SQLiteDB struct{ config SQLiteConfig }

// NewSQLiteDB returns a stub whose methods all fail with ErrSQLiteDisabled.
func NewSQLiteDB(config SQLiteConfig) *SQLiteDB {
	return &SQLiteDB{config: config}
}

func (s *SQLiteDB) Open(ctx context.Context) error { return ErrSQLiteDisabled }
func (s *SQLiteDB) Close() error                   { return nil }
func (s *SQLiteDB) Ping(ctx context.Context) error { return ErrSQLiteDisabled }
func (s *SQLiteDB) DB() *sql.DB                    { return nil }

func (s *SQLiteDB) Health(ctx context.Context) (HealthInfo, error) {
	return HealthInfo{Status: "unhealthy", Message: ErrSQLiteDisabled.Error()}, ErrSQLiteDisabled
}

func (s *SQLiteDB) BeginTx(ctx context.Context) (*sql.Tx, error) {
	return nil, ErrSQLiteDisabled
}
