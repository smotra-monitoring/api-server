package database

import (
	"fmt"
)

// New creates a new database instance based on the provided configuration
// Only PostgresConfig (or a pointer to it) is supported
func New(cfg interface{}) (Database, error) {
	switch c := cfg.(type) {
	case PostgresConfig:
		return NewPostgresDB(c), nil
	case *PostgresConfig:
		if c == nil {
			return nil, fmt.Errorf("postgres config is nil")
		}
		return NewPostgresDB(*c), nil
	default:
		return nil, fmt.Errorf("unsupported database config type: %T", cfg)
	}
}
