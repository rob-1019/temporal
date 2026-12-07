package sql_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/server/common/config"
	"go.temporal.io/server/common/log"
	persistencesql "go.temporal.io/server/common/persistence/sql"
	"go.temporal.io/server/common/persistence/sql/sqlplugin"
	_ "go.temporal.io/server/common/persistence/sql/sqlplugin/sqlite"
	"go.temporal.io/server/common/resolver"
)

// TestVerifyCompatibleVersionSQLiteBuiltInSetup checks that the startup version check still passes for
// sqlite set up by the plugin itself, which records no schema version.
func TestVerifyCompatibleVersionSQLiteBuiltInSetup(t *testing.T) {
	cfg := config.Persistence{
		DefaultStore:    "default",
		VisibilityStore: "default",
		DataStores: map[string]config.DataStore{
			"default": {SQL: &config.SQL{
				PluginName:        sqlplugin.PluginNameSQLite,
				DatabaseName:      "default",
				ConnectAttributes: map[string]string{"mode": "memory", "cache": "private"},
			}},
		},
	}
	require.NoError(t, persistencesql.VerifyCompatibleVersion(cfg, resolver.NewNoopResolver(), log.NewNoopLogger()))
}
