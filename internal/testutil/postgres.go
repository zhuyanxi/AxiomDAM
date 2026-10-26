package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func Database(t *testing.T) string {
	t.Helper()
	connectionString := os.Getenv("AXIOMDAM_TEST_DATABASE_URL")
	if connectionString == "" {
		t.Skip("set AXIOMDAM_TEST_DATABASE_URL to run Postgres integration tests")
	}
	connection, err := pgx.Connect(t.Context(), connectionString)
	if err != nil {
		t.Fatal(err)
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + hex.EncodeToString(random[:])
	if _, err := connection.Exec(t.Context(), "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = connection.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_ = connection.Close(context.Background())
	})
	parsed, err := url.Parse(connectionString)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}
