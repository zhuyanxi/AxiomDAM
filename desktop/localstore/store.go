package localstore

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"database/sql"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	db       *sql.DB
	identity string
	writes   sync.Mutex
}

func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	databaseURL, err := sqliteFileURL(path)
	if err != nil {
		return nil, err
	}
	parameters := url.Values{}
	for _, pragma := range []string{"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)"} {
		parameters.Add("_pragma", pragma)
	}
	databaseURL += "?" + parameters.Encode()
	database, err := sql.Open("sqlite", databaseURL)
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(4)
	database.SetMaxIdleConns(4)
	store := &Store{db: database}
	if err := database.PingContext(ctx); err != nil {
		database.Close()
		return nil, err
	}
	if err := store.migrate(ctx); err != nil {
		database.Close()
		return nil, err
	}
	if err := store.loadIdentity(ctx); err != nil {
		database.Close()
		return nil, err
	}
	if err := store.installRevisionTriggers(ctx); err != nil {
		database.Close()
		return nil, err
	}
	return store, nil
}

func (store *Store) Close() error {
	return store.db.Close()
}

func (store *Store) Identity() string {
	return store.identity
}

func sqliteFileURL(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return formatSQLiteFileURL(absolute), nil
}

// SQLite requires file:///C:/... on Windows; without the leading slash, Go's
// url.URL emits file://C:/... and SQLite rejects "C:" as an invalid authority.
func formatSQLiteFileURL(absolutePath string) string {
	slashed := filepath.ToSlash(absolutePath)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

func (store *Store) migrate(ctx context.Context) error {
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	var applied bool
	if err := transaction.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=1)").Scan(&applied); err != nil {
		return err
	}
	if !applied {
		schema, err := migrations.ReadFile("migrations/001_initial.sql")
		if err != nil {
			return err
		}
		for _, statement := range strings.Split(string(schema), ";") {
			if strings.TrimSpace(statement) == "" {
				continue
			}
			if _, err := transaction.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("apply local catalog migration: %w", err)
			}
		}
		if _, err := transaction.ExecContext(ctx, "INSERT INTO schema_migrations(version, applied_at) VALUES(1, ?)", timestamp(time.Now())); err != nil {
			return err
		}
	}
	return transaction.Commit()
}

func (store *Store) loadIdentity(ctx context.Context) error {
	var identity string
	err := store.db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='library_id'").Scan(&identity)
	if err == nil {
		store.identity = identity
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	} else {
		identity, err = newID()
		if err != nil {
			return err
		}
		if _, err := store.db.ExecContext(ctx, "INSERT INTO metadata(key, value) VALUES('library_id', ?)", identity); err != nil {
			return err
		}
		store.identity = identity
	}
	_, err = store.db.ExecContext(ctx, "INSERT OR IGNORE INTO metadata(key, value) VALUES('catalog_revision', '0')")
	return err
}

func (store *Store) installRevisionTriggers(ctx context.Context) error {
	for _, table := range []string{"assets", "versions", "collections", "asset_collections", "shares", "asset_relations"} {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			name := "catalog_revision_" + table + "_" + strings.ToLower(operation)
			statement := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s AFTER %s ON %s BEGIN
				UPDATE metadata SET value=CAST(CAST(value AS INTEGER)+1 AS TEXT) WHERE key='catalog_revision';
			END`, name, operation, table)
			if _, err := store.db.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("install local catalog revision trigger: %w", err)
			}
		}
	}
	return nil
}

func (store *Store) Revision(ctx context.Context) (int64, error) {
	var revision int64
	err := store.db.QueryRowContext(ctx, "SELECT CAST(value AS INTEGER) FROM metadata WHERE key='catalog_revision'").Scan(&revision)
	return revision, err
}

func (store *Store) BlobRoots(ctx context.Context) ([]string, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT blob_ref FROM versions
		UNION SELECT thumbnail_ref FROM versions WHERE thumbnail_ref<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roots := []string{}
	for rows.Next() {
		var reference string
		if err := rows.Scan(&reference); err != nil {
			return nil, err
		}
		roots = append(roots, reference)
	}
	return roots, rows.Err()
}

func newID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func timestamp(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseTimestamp(value sql.NullString) *time.Time {
	if !value.Valid || value.String == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}

func databaseError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil && (strings.Contains(err.Error(), "UNIQUE constraint failed") || strings.Contains(err.Error(), "FOREIGN KEY constraint failed")) {
		return ErrConflict
	}
	return err
}

func checkRows(rows *sql.Rows) error {
	if err := rows.Err(); err != nil {
		return err
	}
	return rows.Close()
}

var _ fs.FS = migrations
