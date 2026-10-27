package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func (storage *Store) AcquireLease(ctx context.Context) (func(), error) {
	connection, err := storage.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	var key int64
	if err := connection.QueryRow(ctx, "SELECT hashtextextended(id::text, 1926615942) FROM library_identity WHERE singleton").Scan(&key); err != nil {
		connection.Release()
		return nil, err
	}
	if err := connection.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&acquired); err != nil {
		connection.Release()
		return nil, err
	}
	if !acquired {
		connection.Release()
		return nil, errors.New("catalog is in use; stop the application before maintenance")
	}
	return func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = connection.Exec(cleanup, "SELECT pg_advisory_unlock($1)", key)
		connection.Release()
	}, nil
}

func (storage *Store) Identity(ctx context.Context) (string, error) {
	var identity string
	err := storage.pool.QueryRow(ctx, "SELECT id::text FROM library_identity WHERE singleton").Scan(&identity)
	return identity, err
}

func (storage *Store) BlobRoots(ctx context.Context) ([]string, error) {
	rows, err := storage.pool.Query(ctx, `SELECT blob_ref FROM versions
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

type Cleanup struct {
	Roots       []string
	AssetIDs    []string
	Versions    int
	Relations   int
	transaction pgx.Tx
}

func (storage *Store) PrepareCleanup(ctx context.Context, cutoff *time.Time) (*Cleanup, error) {
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	cleanup := &Cleanup{transaction: transaction, AssetIDs: []string{}, Roots: []string{}}
	ready := false
	defer func() {
		if !ready {
			transaction.Rollback(ctx)
		}
	}()
	if _, err := transaction.Exec(ctx, "LOCK TABLE assets, versions, shares IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return nil, err
	}
	if cutoff != nil {
		rows, err := transaction.Query(ctx, "SELECT id::text FROM assets WHERE deleted_at IS NOT NULL AND deleted_at<$1 ORDER BY id", cutoff)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			cleanup.AssetIDs = append(cleanup.AssetIDs, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if err := transaction.QueryRow(ctx, "SELECT COUNT(*) FROM versions WHERE asset_id=ANY($1::uuid[])", cleanup.AssetIDs).Scan(&cleanup.Versions); err != nil {
		return nil, err
	}
	if err := transaction.QueryRow(ctx, "SELECT COUNT(*) FROM asset_relations WHERE source_id=ANY($1::uuid[]) OR target_id=ANY($1::uuid[])", cleanup.AssetIDs).Scan(&cleanup.Relations); err != nil {
		return nil, err
	}
	rows, err := transaction.Query(ctx, `SELECT blob_ref FROM versions WHERE NOT (asset_id=ANY($1::uuid[]))
        UNION SELECT thumbnail_ref FROM versions WHERE thumbnail_ref<>'' AND NOT (asset_id=ANY($1::uuid[]))`, cleanup.AssetIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var reference string
		if err := rows.Scan(&reference); err != nil {
			rows.Close()
			return nil, err
		}
		cleanup.Roots = append(cleanup.Roots, reference)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ready = true
	return cleanup, nil
}

func (cleanup *Cleanup) Commit(ctx context.Context) error {
	for _, statement := range []string{
		"DELETE FROM shares WHERE asset_id=ANY($1::uuid[])",
		"DELETE FROM versions WHERE asset_id=ANY($1::uuid[])",
		"DELETE FROM assets WHERE id=ANY($1::uuid[])",
	} {
		if _, err := cleanup.transaction.Exec(ctx, statement, cleanup.AssetIDs); err != nil {
			return err
		}
	}
	return cleanup.transaction.Commit(ctx)
}

func (cleanup *Cleanup) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = cleanup.transaction.Rollback(ctx)
}
