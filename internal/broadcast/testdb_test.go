package broadcast

// Mirrors internal/database/testdb_test.go's isolated-schema pattern (also
// duplicated in internal/api): package-external tests can't reuse that
// file's unexported helpers.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func baseTestDSN(t testing.TB) string {
	t.Helper()
	if dsn := os.Getenv("MAILX_TEST_DATABASE_URL"); dsn != "" {
		return dsn
	}
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	return fmt.Sprintf("postgres://%s@localhost:5432/mailx_test?sslmode=disable", user)
}

func newTestDB(t testing.TB) *database.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, baseTestDSN(t))
	if err != nil {
		t.Skipf("no local PostgreSQL available for integration tests: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("no local PostgreSQL available for integration tests: %v", err)
	}

	b := make([]byte, 8)
	_, _ = rand.Read(b)
	schema := "mailx_broadcast_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, `CREATE SCHEMA "`+schema+`"`); err != nil {
		admin.Close()
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(dropCtx, `DROP SCHEMA "`+schema+`" CASCADE`)
		admin.Close()
	})

	dsn := baseTestDSN(t) + "&search_path=" + schema
	db, err := database.Open(ctx, database.Config{DSN: dsn, MaxConns: 4})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	testDSNs.Store(db, dsn)
	return db
}

// testDSNs remembers each test database's DSN so a test can run setup SQL
// the database package does not export (testSQL).
var testDSNs sync.Map

func testSQL(t testing.TB, db *database.DB, sql string, args ...any) {
	t.Helper()
	dsn, _ := testDSNs.Load(db)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn.(string))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func newTestTenant(t testing.TB, db *database.DB) database.Tenant {
	t.Helper()
	tenant, err := db.CreateTenant(context.Background(), "test-tenant")
	if err != nil {
		t.Fatal(err)
	}
	return tenant
}

func verifyTestDomain(t testing.TB, db *database.DB, tenantID, name string) database.Domain {
	t.Helper()
	ctx := context.Background()
	d, err := db.CreateDomain(ctx, tenantID, name, "test-token-"+name)
	if err != nil {
		t.Fatal(err)
	}
	d, err = db.RecordDomainCheck(ctx, tenantID, d.ID, true, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return d
}
