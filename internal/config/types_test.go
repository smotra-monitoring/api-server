package config

import (
	"testing"

	"github.com/smotra-monitoring/server/internal/database"
)

func TestTypes_PostgresConfig(t *testing.T) {
	cfg := Default()
	pgsql := database.DefaultPostgresConfig()
	cfg.PostgresConfig = &pgsql

	if err := cfg.Validate(); err != nil {
		t.Errorf("Valid postgres config failed validation: %v", err)
	}
}
