package clitest

import (
	"fmt"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/server/common/config"
	"go.temporal.io/server/common/dynamicconfig"
	"go.temporal.io/server/common/log"
	persistencetests "go.temporal.io/server/common/persistence/persistence-tests"
	persistencesql "go.temporal.io/server/common/persistence/sql"
	"go.temporal.io/server/common/primitives"
	"go.temporal.io/server/common/resolver"
	"go.temporal.io/server/tools/sql"
)

type (
	// VersionTestSuite defines a test suite
	VersionTestSuite struct {
		*require.Assertions // override suite.Suite.Assertions with require.Assertions; this means that s.NotNil(nil) will stop the test, not merely log an error
		suite.Suite

		host                         string
		port                         string
		pluginName                   string
		executionSchemaFileLocation  string
		visibilitySchemaFileLocation string
	}
)

// NewVersionTestSuite returns a test suite
func NewVersionTestSuite(
	host string,
	port string,
	pluginName string,
	executionSchemaFileLocation string,
	visibilitySchemaFileLocation string,
) *VersionTestSuite {
	return &VersionTestSuite{
		host:                         host,
		port:                         port,
		pluginName:                   pluginName,
		executionSchemaFileLocation:  executionSchemaFileLocation,
		visibilitySchemaFileLocation: visibilitySchemaFileLocation,
	}
}

// SetupTest setups test suite
func (s *VersionTestSuite) SetupTest() {
	s.Assertions = require.New(s.T()) // Have to define our overridden assertions in the test setup. If we did it earlier, s.T() will return nil
}

// TestVerifyCompatibleVersion test
func (s *VersionTestSuite) TestVerifyCompatibleVersion() {
	database := persistencetests.GenerateRandomDBName()
	visDatabase := persistencetests.GenerateRandomDBName()

	defer s.createDatabase(database)()
	defer s.createDatabase(visDatabase)()
	err := sql.RunTool([]string{
		"./tool",
		"-ep", s.host,
		"-p", s.port,
		"-u", testUser,
		"-pw", testPassword,
		"-db", database,
		"-pl", s.pluginName,
		"-q",
		"setup-schema",
		"-f", s.executionSchemaFileLocation,
		"-version", "10.0",
		"-o",
	})
	s.NoError(err)
	err = sql.RunTool([]string{
		"./tool",
		"-ep", s.host,
		"-p", s.port,
		"-u", testUser,
		"-pw", testPassword,
		"-db", visDatabase,
		"-pl", s.pluginName,
		"-q",
		"setup-schema",
		"-f", s.visibilitySchemaFileLocation,
		"-version", "10.0",
		"-o",
	})
	s.NoError(err)

	defaultCfg := config.SQL{
		ConnectAddr:  fmt.Sprintf("%v:%v", s.host, s.port),
		User:         testUser,
		Password:     testPassword,
		PluginName:   s.pluginName,
		DatabaseName: database,
	}
	visibilityCfg := defaultCfg
	visibilityCfg.DatabaseName = visDatabase
	cfg := config.Persistence{
		DefaultStore:    "default",
		VisibilityStore: "visibility",
		DataStores: map[string]config.DataStore{
			"default":    {SQL: &defaultCfg},
			"visibility": {SQL: &visibilityCfg},
		},
		TransactionSizeLimit: dynamicconfig.GetIntPropertyFn(primitives.DefaultTransactionSizeLimit),
	}
	s.NoError(persistencesql.VerifyCompatibleVersion(cfg, resolver.NewNoopResolver(), log.NewNoopLogger()))
}

// TestVerifyCompatibleVersionSharedDatabase covers the default and visibility stores sharing one
// database, each recording its schema version under its own key.
func (s *VersionTestSuite) TestVerifyCompatibleVersionSharedDatabase() {
	database := persistencetests.GenerateRandomDBName()
	visibilityKey := database + "_visibility"
	defer s.createDatabase(database)()

	// The default store is set up first with the higher version. Without separate keys, the
	// visibility setup would read that version, skip, and leave the default store's row in place.
	s.setupSchema(database, "", s.executionSchemaFileLocation, "20.0")
	s.setupSchema(database, visibilityKey, s.visibilitySchemaFileLocation, "10.0")

	s.Equal("20.0", s.readSchemaVersion(database, ""))
	s.Equal("10.0", s.readSchemaVersion(database, visibilityKey))

	defaultCfg := config.SQL{
		ConnectAddr:  fmt.Sprintf("%v:%v", s.host, s.port),
		User:         testUser,
		Password:     testPassword,
		PluginName:   s.pluginName,
		DatabaseName: database,
	}
	visibilityCfg := defaultCfg
	visibilityCfg.SchemaVersionKey = visibilityKey
	cfg := config.Persistence{
		DefaultStore:    "default",
		VisibilityStore: "visibility",
		DataStores: map[string]config.DataStore{
			"default":    {SQL: &defaultCfg},
			"visibility": {SQL: &visibilityCfg},
		},
		TransactionSizeLimit: dynamicconfig.GetIntPropertyFn(primitives.DefaultTransactionSizeLimit),
	}
	s.NoError(persistencesql.VerifyCompatibleVersion(cfg, resolver.NewNoopResolver(), log.NewNoopLogger()))

	// A key with no recorded version fails the check instead of falling back to another store's row.
	missingKey := database + "_missing"
	visibilityCfg.SchemaVersionKey = missingKey
	s.ErrorContains(persistencesql.VerifyCompatibleVersion(cfg, resolver.NewNoopResolver(), log.NewNoopLogger()), missingKey)
}

// TestOverwriteRefusedWithSchemaVersionKey checks that --overwrite, which drops every table in the
// database, is refused for a store that shares its database with another store.
func (s *VersionTestSuite) TestOverwriteRefusedWithSchemaVersionKey() {
	database := persistencetests.GenerateRandomDBName()
	visibilityKey := database + "_visibility"
	defer s.createDatabase(database)()

	s.setupSchema(database, "", s.executionSchemaFileLocation, "20.0")
	s.setupSchema(database, visibilityKey, s.visibilitySchemaFileLocation, "10.0")

	// The tool runs with -q, so a refused command returns no error here; the database must be untouched.
	s.setupSchema(database, visibilityKey, s.visibilitySchemaFileLocation, "10.0", "-o")

	s.Equal("20.0", s.readSchemaVersion(database, ""))
	s.Equal("10.0", s.readSchemaVersion(database, visibilityKey))
	conn, err := newTestConn(database, s.host, s.port, s.pluginName)
	s.NoError(err)
	defer conn.Close()
	tables, err := conn.ListTables()
	s.NoError(err)
	s.Contains(tables, "executions")
}

func (s *VersionTestSuite) setupSchema(database string, schemaVersionKey string, schemaFile string, version string, extraArgs ...string) {
	args := []string{
		"./tool",
		"-ep", s.host,
		"-p", s.port,
		"-u", testUser,
		"-pw", testPassword,
		"-db", database,
		"-pl", s.pluginName,
		"-q",
	}
	if schemaVersionKey != "" {
		args = append(args, "--schema-version-key", schemaVersionKey)
	}
	args = append(args, "setup-schema", "-f", schemaFile, "-version", version)
	args = append(args, extraArgs...)
	s.NoError(sql.RunTool(args))
}

func (s *VersionTestSuite) readSchemaVersion(database string, schemaVersionKey string) string {
	conn, err := sql.NewConnection(&config.SQL{
		ConnectAddr:      fmt.Sprintf("%v:%v", s.host, s.port),
		User:             testUser,
		Password:         testPassword,
		PluginName:       s.pluginName,
		DatabaseName:     database,
		SchemaVersionKey: schemaVersionKey,
	}, log.NewNoopLogger())
	s.NoError(err)
	defer conn.Close()
	version, err := conn.ReadSchemaVersion()
	s.NoError(err)
	return version
}

func (s *VersionTestSuite) createDatabase(database string) func() {
	connection, err := newTestConn("", s.host, s.port, s.pluginName)
	s.NoError(err)
	err = connection.CreateDatabase(database)
	s.NoError(err)
	return func() {
		s.NoError(connection.DropDatabase(database))
		connection.Close()
	}
}
