// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package database

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/agntcy/dir/server/database/config"
	gormdb "github.com/agntcy/dir/server/database/gorm"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/logging"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

var logger = logging.Logger("database")

type DB string

const (
	SQLite              DB = "sqlite"
	Postgres            DB = "postgres"
	defaultMaxIdleConns    = 10
)

func New(cfg config.Config) (types.DatabaseAPI, error) {
	switch db := DB(cfg.Type); db {
	case SQLite:
		logger.Info("Initializing SQLite database", "path", cfg.SQLite.Path)

		sqliteDB, err := newSQLite(cfg.SQLite)
		if err != nil {
			return nil, fmt.Errorf("failed to create SQLite database: %w", err)
		}

		return sqliteDB, nil
	case Postgres:
		logger.Info("Initializing PostgreSQL database", "host", cfg.Postgres.Host, "port", cfg.Postgres.Port, "database", cfg.Postgres.Database)

		postgresDB, err := newPostgres(cfg.Postgres)
		if err != nil {
			return nil, fmt.Errorf("failed to create PostgreSQL database: %w", err)
		}

		return postgresDB, nil
	default:
		return nil, fmt.Errorf("unsupported database=%s", db)
	}
}

func newCustomLogger() gormlogger.Interface {
	// Create a custom logger configuration that ignores "record not found" errors
	// since these are expected during normal operation (checking if records exist)
	return gormlogger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
		gormlogger.Config{
			SlowThreshold:             200 * time.Millisecond, //nolint:mnd
			LogLevel:                  gormlogger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  true,
		},
	)
}

// isMemoryDSN returns true for SQLite in-memory connection strings
// (e.g. ":memory:", "file::memory:", "file::memory:?cache=shared").
func isMemoryDSN(path string) bool {
	return path == ":memory:" || strings.HasPrefix(path, "file::memory:")
}

// sqliteDSN turns on foreign keys for every connection the pool opens. SQLite
// keeps them per connection, so a PRAGMA run once covers one connection only;
// on the others, deleting a record would not cascade to its modules, skills
// and locators, and a record pushed again after a delete would list each
// module twice.
func sqliteDSN(path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}

	return path + sep + "_pragma=foreign_keys(1)"
}

// newSQLite creates a new database connection using the pure-Go SQLite driver.
func newSQLite(cfg config.SQLiteConfig) (*gormdb.DB, error) {
	path := cfg.Path
	if path == "" {
		path = config.DefaultSQLitePath
	}

	if !isMemoryDSN(path) {
		path = config.EnsureFilePath(path)
	}

	db, err := gorm.Open(sqlite.Open(sqliteDSN(path)), &gorm.Config{
		Logger: newCustomLogger(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to SQLite database: %w", err)
	}

	if err := configureSQLPool(db); err != nil {
		return nil, fmt.Errorf("failed to configure SQLite connection pool: %w", err)
	}

	// SQLite does not enforce foreign keys by default; enable for CASCADE support.
	if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
		return nil, fmt.Errorf("failed to enable SQLite foreign keys: %w", err)
	}

	gdb, err := gormdb.New(db)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize SQLite database: %w", err)
	}

	return gdb, nil
}

// newPostgres creates a new database connection using PostgreSQL driver.
func newPostgres(cfg config.PostgresConfig) (*gormdb.DB, error) {
	db, err := NewPostgresGormDb(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to PostgreSQL database: %w", err)
	}

	gdb, err := gormdb.New(db)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize PostgreSQL database: %w", err)
	}

	return gdb, nil
}

func NewPostgresGormDb(cfg config.PostgresConfig) (*gorm.DB, error) {
	host := cfg.Host
	if host == "" {
		host = config.DefaultPostgresHost
	}

	port := cfg.Port
	if port == 0 {
		port = config.DefaultPostgresPort
	}

	database := cfg.Database
	if database == "" {
		database = config.DefaultPostgresDatabase
	}

	sslMode := "disable"
	if cfg.SSLMode != "" {
		sslMode = cfg.SSLMode
	}

	dsn := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		host, port, cfg.Username, cfg.Password, database, sslMode)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: newCustomLogger(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open PostgreSQL database: %w", err)
	}

	if err := configureSQLPool(db); err != nil {
		return nil, fmt.Errorf("failed to configure PostgreSQL connection pool: %w", err)
	}

	return db, nil
}

func configureSQLPool(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}

	sqlDB.SetMaxIdleConns(defaultMaxIdleConns)

	return nil
}
