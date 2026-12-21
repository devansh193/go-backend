package testing

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"reet/backend/internal/config"
	"reet/backend/internal/database"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

type TestDB struct {
	Pool      *pgxpool.Pool
	Container testcontainers.Container
	Config    *config.Config
}

// SetupTestDB creates a fresh database with migrations applied. With REET_TEST_DB_DSN set
// (e.g. postgres://user@localhost:5432/postgres) it uses that server; otherwise it starts
// a Postgres container (needs Docker).
func SetupTestDB(t *testing.T) (*TestDB, func()) {
	t.Helper()
	if dsn := os.Getenv("REET_TEST_DB_DSN"); dsn != "" {
		return setupLocalTestDB(t, dsn)
	}

	ctx := context.Background()
	dbName := fmt.Sprintf("test_db_%s", uuid.New().String()[:8])
	dbUser := "testuser"
	dbPassword := "testpassword"

	req := testcontainers.ContainerRequest{
		Image:        "postgres:17-alpine",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_DB":       dbName,
			"POSTGRES_USER":     dbUser,
			"POSTGRES_PASSWORD": dbPassword,
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").WithStartupTimeout(30 * time.Second),
	}

	pgContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	require.NoError(t, err, "failed to start postgres container")

	host, err := pgContainer.Host(ctx)
	require.NoError(t, err, "failed to get container host")

	mappedPort, err := pgContainer.MappedPort(ctx, "5432")
	require.NoError(t, err, "failed to get mapped port")
	port := int(mappedPort.Num())

	// Make sure the test cleans up the container
	t.Cleanup(func() {
		if err := pgContainer.Terminate(ctx); err != nil {
			t.Logf("failed to terminate container: %v", err)
		}
	})

	// Create configuration
	cfg := &config.Config{
		Database: config.DatabaseConfig{
			Host:            host,
			Port:            port,
			User:            dbUser,
			Password:        dbPassword,
			Name:            dbName,
			SSLMode:         "disable",
			MaxOpenConns:    testPoolSize,
			MaxIdleConns:    25,
			ConnMaxLifetime: 300,
			ConnMaxIdleTime: 300,
		},
		Primary: config.Primary{
			Env: "test",
		},
		Server: config.ServerConfig{
			Port:               "8080",
			ReadTimeout:        30,
			WriteTimeout:       30,
			IdleTimeout:        30,
			CORSAllowedOrigins: []string{"*"},
		},
		Integration: testIntegration,
		Redis:       config.RedisConfig{Address: testRedisAddr()},
		Auth:        testAuth,
	}

	logger := zerolog.New(zerolog.NewConsoleWriter()).With().Timestamp().Logger()

	var db *database.Database
	var lastErr error
	for i := 0; i < 5; i++ {
		// Sleep before first attempt too to give PostgreSQL time to initialize
		time.Sleep(2 * time.Second)

		db, lastErr = database.New(cfg, &logger, nil)
		if lastErr == nil {
			// Try a ping to verify the connection
			if err := db.Pool.Ping(ctx); err == nil {
				break
			} else {
				lastErr = err
				logger.Warn().Err(err).Msg("Failed to ping database, will retry")
				db.Pool.Close() // Close the failed connection
			}
		} else {
			logger.Warn().Err(lastErr).Msgf("Failed to connect to database (attempt %d/5)", i+1)
		}
	}
	require.NoError(t, lastErr, "failed to connect to database after multiple attempts")

	// Apply migrations
	err = database.Migrate(ctx, &logger, cfg)
	require.NoError(t, err, "failed to apply database migrations")

	testDB := &TestDB{
		Pool:      db.Pool,
		Container: pgContainer,
		Config:    cfg,
	}

	// Return cleanup function that just closes the pool (container is managed by t.Cleanup)
	cleanup := func() {
		if db.Pool != nil {
			db.Pool.Close()
		}
	}

	return testDB, cleanup
}

// CleanupTestDB closes the database connection and terminates the container
func (db *TestDB) CleanupTestDB(ctx context.Context, logger *zerolog.Logger) error {
	logger.Info().Msg("cleaning up test database")

	if db.Pool != nil {
		db.Pool.Close()
	}

	if db.Container != nil {
		if err := db.Container.Terminate(ctx); err != nil {
			return fmt.Errorf("failed to terminate container: %w", err)
		}
	}

	return nil
}

var (
	testAuth = config.AuthConfig{
		SecretKey:     "test-secret-test-secret-test-secret-0123",
		EncryptionKey: "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
	}
	testIntegration = config.IntegrationConfig{ResendAPIKey: "test-key", EmailFrom: "Reet <test@example.com>"}
)

// setupLocalTestDB creates test_db_<random> on an existing server and drops it after the test.
func setupLocalTestDB(t *testing.T, adminDSN string) (*TestDB, func()) {
	t.Helper()
	ctx := context.Background()

	adminCfg, err := pgx.ParseConfig(adminDSN)
	require.NoError(t, err, "parse REET_TEST_DB_DSN")
	admin, err := pgx.ConnectConfig(ctx, adminCfg)
	require.NoError(t, err, "connect to REET_TEST_DB_DSN")
	defer admin.Close(ctx)

	dbName := fmt.Sprintf("test_db_%s", strings.ReplaceAll(uuid.New().String()[:8], "-", ""))
	_, err = admin.Exec(ctx, "CREATE DATABASE "+dbName)
	require.NoError(t, err, "create test database")

	t.Cleanup(func() {
		conn, err := pgx.ConnectConfig(context.Background(), adminCfg)
		if err != nil {
			t.Logf("drop test database: %v", err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)"); err != nil {
			t.Logf("drop test database: %v", err)
		}
	})

	cfg := &config.Config{
		Database: config.DatabaseConfig{
			Host: adminCfg.Host, Port: int(adminCfg.Port), User: adminCfg.User, Password: adminCfg.Password,
			Name: dbName, SSLMode: "disable",
			MaxOpenConns: testPoolSize, MaxIdleConns: testPoolSize, ConnMaxLifetime: 300, ConnMaxIdleTime: 300,
		},
		Primary:     config.Primary{Env: "test"},
		Server:      config.ServerConfig{Port: "8080", ReadTimeout: 30, WriteTimeout: 30, IdleTimeout: 30, CORSAllowedOrigins: []string{"*"}},
		Integration: testIntegration,
		Redis:       config.RedisConfig{Address: testRedisAddr()},
		Auth:        testAuth,
	}

	logger := zerolog.Nop()
	require.NoError(t, database.Migrate(ctx, &logger, cfg), "apply migrations")
	db, err := database.New(cfg, &logger, nil)
	require.NoError(t, err, "connect to test database")

	return &TestDB{Pool: db.Pool, Config: cfg}, func() { db.Pool.Close() }
}

// testPoolSize is small on purpose: code that needs a second connection while holding one
// (a pool query inside a transaction) deadlocks here under concurrent tests instead of in production.
const testPoolSize = 2

// testRedisAddr is REET_TEST_REDIS_ADDR, or localhost:6380 (Redis from docker/docker-compose.yml).
func testRedisAddr() string {
	if addr := os.Getenv("REET_TEST_REDIS_ADDR"); addr != "" {
		return addr
	}
	return "localhost:6380"
}
