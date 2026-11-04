package localstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func (store *Store) IsEmpty(ctx context.Context) (bool, error) {
	var count int
	err := store.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM assets) + (SELECT COUNT(*) FROM versions) +
		(SELECT COUNT(*) FROM collections) + (SELECT COUNT(*) FROM shares) +
		(SELECT COUNT(*) FROM asset_relations)`).Scan(&count)
	return count == 0, err
}

func (store *Store) ChangeCounter(ctx context.Context) (int64, error) {
	return store.Revision(ctx)
}

func (store *Store) SnapshotTo(ctx context.Context, destination string) error {
	_, err := store.Snapshot(ctx, destination)
	return err
}

func (store *Store) Snapshot(ctx context.Context, destination string) (int64, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	revision, err := store.Revision(ctx)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return 0, err
	}
	if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	if _, err := store.db.ExecContext(ctx, "VACUUM INTO ?", destination); err != nil {
		return 0, fmt.Errorf("create consistent SQLite snapshot: %w", err)
	}
	file, err := os.OpenFile(destination, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return 0, err
	}
	return revision, nil
}

func SnapshotIdentity(ctx context.Context, path string) (string, error) {
	database, err := openSnapshot(ctx, path)
	if err != nil {
		return "", err
	}
	defer database.Close()
	var integrity string
	if err := database.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return "", err
	}
	if integrity != "ok" {
		return "", fmt.Errorf("SQLite snapshot integrity check failed: %s", integrity)
	}
	var identity string
	if err := database.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='library_id'").Scan(&identity); err != nil {
		return "", err
	}
	var version int
	if err := database.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
		return "", err
	}
	if version != 1 {
		return "", fmt.Errorf("unsupported remote catalog schema version %d", version)
	}
	return identity, nil
}

func RewriteSnapshotIdentity(ctx context.Context, path, expectedIdentity, targetIdentity string) error {
	database, err := openSnapshot(ctx, path)
	if err != nil {
		return err
	}
	defer database.Close()
	transaction, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	var currentIdentity string
	if err := transaction.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='library_id'").Scan(&currentIdentity); err != nil {
		return err
	}
	if expectedIdentity != "" && currentIdentity != expectedIdentity {
		return errors.New("SQLite snapshot identity changed unexpectedly")
	}
	if _, err := transaction.ExecContext(ctx, "UPDATE metadata SET value=? WHERE key='library_id'", targetIdentity); err != nil {
		return err
	}
	return transaction.Commit()
}

func SnapshotRevision(ctx context.Context, path string) (int64, error) {
	database, err := openSnapshot(ctx, path)
	if err != nil {
		return 0, err
	}
	defer database.Close()
	var revision int64
	err = database.QueryRowContext(ctx, "SELECT CAST(value AS INTEGER) FROM metadata WHERE key='catalog_revision'").Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return revision, err
}

func SnapshotBlobRoots(ctx context.Context, path string) ([]string, error) {
	database, err := openSnapshot(ctx, path)
	if err != nil {
		return nil, err
	}
	defer database.Close()
	rows, err := database.QueryContext(ctx, `SELECT blob_ref FROM versions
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

func (store *Store) RestoreSnapshot(ctx context.Context, path, expectedIdentity string) (string, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	remoteIdentity, err := SnapshotIdentity(ctx, path)
	if err != nil {
		return "", err
	}
	if expectedIdentity != "" && remoteIdentity != expectedIdentity {
		return "", errors.New("remote catalog identity does not match its manifest")
	}
	remoteRevision, err := SnapshotRevision(ctx, path)
	if err != nil {
		return "", err
	}
	localEmpty, err := store.IsEmpty(ctx)
	if err != nil {
		return "", err
	}
	if remoteIdentity != store.identity && !localEmpty {
		return "", errors.New("local and remote catalogs have different identities")
	}
	connection, err := store.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	if _, err := connection.ExecContext(ctx, "ATTACH DATABASE ? AS remote_catalog", path); err != nil {
		return "", err
	}
	defer connection.ExecContext(context.Background(), "DETACH DATABASE remote_catalog")
	transaction, err := connection.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer transaction.Rollback()
	for _, statement := range []string{
		"DELETE FROM shares",
		"DELETE FROM asset_relations",
		"DELETE FROM asset_collections",
		"DELETE FROM versions",
		"DELETE FROM assets",
		"DELETE FROM collections",
		"DELETE FROM metadata",
		"INSERT INTO metadata SELECT * FROM remote_catalog.metadata",
		"INSERT INTO collections SELECT * FROM remote_catalog.collections",
		"INSERT INTO assets SELECT * FROM remote_catalog.assets",
		"INSERT INTO versions SELECT * FROM remote_catalog.versions",
		"INSERT INTO asset_collections SELECT * FROM remote_catalog.asset_collections",
		"INSERT INTO shares SELECT * FROM remote_catalog.shares",
		"INSERT INTO asset_relations SELECT * FROM remote_catalog.asset_relations",
	} {
		if _, err := transaction.ExecContext(ctx, statement); err != nil {
			return "", fmt.Errorf("restore remote catalog: %w", err)
		}
	}
	if _, err := transaction.ExecContext(ctx, "UPDATE metadata SET value=? WHERE key='catalog_revision'", fmt.Sprint(remoteRevision)); err != nil {
		return "", err
	}
	if err := transaction.Commit(); err != nil {
		return "", err
	}
	store.identity = remoteIdentity
	return remoteIdentity, nil
}

func openSnapshot(ctx context.Context, path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(absolute)}).String()
	query := url.Values{}
	query.Add("_pragma", "foreign_keys(1)")
	database, err := sql.Open("sqlite", fileURL+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	if err := database.PingContext(ctx); err != nil {
		database.Close()
		return nil, err
	}
	return database, nil
}

func cleanObjectPrefix(prefix string) (string, error) {
	value := strings.Trim(strings.TrimSpace(prefix), "/")
	if value == "" {
		return "", nil
	}
	cleaned := filepath.ToSlash(filepath.Clean(value))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "//") {
		return "", errors.New("sync prefix is invalid")
	}
	return cleaned, nil
}
