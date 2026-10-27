package catalog

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
)

type TagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Library struct {
	AssetCount    int            `json:"asset_count"`
	VersionCount  int            `json:"version_count"`
	FavoriteCount int            `json:"favorite_count"`
	TrashCount    int            `json:"trash_count"`
	SharedCount   int            `json:"shared_count"`
	OriginalBytes int64          `json:"original_bytes"`
	Kinds         map[string]int `json:"kinds"`
	Tags          []TagCount     `json:"tags"`
	FieldFacets   []FieldFacet   `json:"field_facets"`
	Collections   []Collection   `json:"collections"`
}

func (storage *Store) Library(ctx context.Context) (Library, error) {
	library := Library{Kinds: map[string]int{}, Tags: []TagCount{}, FieldFacets: []FieldFacet{}, Collections: []Collection{}}
	err := storage.pool.QueryRow(ctx, `SELECT
        COUNT(*) FILTER (WHERE deleted_at IS NULL),
        COUNT(*) FILTER (WHERE deleted_at IS NULL AND favorite),
        COUNT(*) FILTER (WHERE deleted_at IS NOT NULL),
        (SELECT COUNT(*) FROM versions),
        COALESCE((SELECT SUM(size) FROM versions), 0),
        COUNT(*) FILTER (WHERE deleted_at IS NULL AND EXISTS(
            SELECT 1 FROM shares s WHERE s.asset_id=assets.id AND s.revoked_at IS NULL AND s.expires_at>now()))
        FROM assets`).Scan(&library.AssetCount, &library.FavoriteCount, &library.TrashCount,
		&library.VersionCount, &library.OriginalBytes, &library.SharedCount)
	if err != nil {
		return library, err
	}
	rows, err := storage.pool.Query(ctx, `SELECT v.kind, COUNT(*) FROM assets a
        JOIN versions v ON v.id=a.current_version_id WHERE a.deleted_at IS NULL GROUP BY v.kind`)
	if err != nil {
		return library, err
	}
	for rows.Next() {
		var kind string
		var count int
		if err := rows.Scan(&kind, &count); err != nil {
			rows.Close()
			return library, err
		}
		library.Kinds[kind] = count
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return library, err
	}
	rows, err = storage.pool.Query(ctx, `SELECT tag, COUNT(*) FROM assets a,
        unnest(a.tags) tag WHERE a.deleted_at IS NULL GROUP BY tag ORDER BY COUNT(*) DESC, tag LIMIT 60`)
	if err != nil {
		return library, err
	}
	for rows.Next() {
		var tag TagCount
		if err := rows.Scan(&tag.Name, &tag.Count); err != nil {
			rows.Close()
			return library, err
		}
		library.Tags = append(library.Tags, tag)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return library, err
	}
	rows, err = storage.pool.Query(ctx, `WITH grouped AS (
        SELECT entry.key, entry.value, COUNT(*) AS value_count
        FROM assets a CROSS JOIN LATERAL jsonb_each_text(a.fields) AS entry
        WHERE a.deleted_at IS NULL
        GROUP BY entry.key, entry.value
    ), ranked AS (
        SELECT key, value, value_count,
            SUM(value_count) OVER (PARTITION BY key) AS key_count,
            ROW_NUMBER() OVER (PARTITION BY key ORDER BY value_count DESC, value) AS value_rank
        FROM grouped
    ), popular_keys AS (
        SELECT key, MAX(key_count) AS key_count FROM ranked
        GROUP BY key ORDER BY MAX(key_count) DESC, key LIMIT 30
    )
    SELECT r.key, r.value, r.value_count FROM ranked r
    JOIN popular_keys p ON p.key=r.key
    WHERE r.value_rank<=30 ORDER BY p.key_count DESC, r.key, r.value_rank`)
	if err != nil {
		return library, err
	}
	fieldIndexes := map[string]int{}
	for rows.Next() {
		var key string
		var facet FieldValueFacet
		if err := rows.Scan(&key, &facet.Value, &facet.Count); err != nil {
			rows.Close()
			return library, err
		}
		index, exists := fieldIndexes[key]
		if !exists {
			index = len(library.FieldFacets)
			fieldIndexes[key] = index
			library.FieldFacets = append(library.FieldFacets, FieldFacet{Key: key, Values: []FieldValueFacet{}})
		}
		library.FieldFacets[index].Values = append(library.FieldFacets[index].Values, facet)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return library, err
	}
	rows, err = storage.pool.Query(ctx, `SELECT c.id::text, c.name, COUNT(a.id) FROM collections c
        LEFT JOIN asset_collections ac ON ac.collection_id=c.id
        LEFT JOIN assets a ON a.id=ac.asset_id AND a.deleted_at IS NULL
        GROUP BY c.id ORDER BY lower(c.name)`)
	if err != nil {
		return library, err
	}
	defer rows.Close()
	for rows.Next() {
		var collection Collection
		if err := rows.Scan(&collection.ID, &collection.Name, &collection.Count); err != nil {
			return library, err
		}
		library.Collections = append(library.Collections, collection)
	}
	return library, rows.Err()
}

func (storage *Store) CreateCollection(ctx context.Context, name string) (Collection, error) {
	var collection Collection
	err := storage.pool.QueryRow(ctx, "INSERT INTO collections(name) VALUES($1) RETURNING id::text, name", strings.TrimSpace(name)).Scan(&collection.ID, &collection.Name)
	return collection, databaseError(err)
}

func (storage *Store) DeleteCollection(ctx context.Context, id string) error {
	result, err := storage.pool.Exec(ctx, "DELETE FROM collections WHERE id=$1", id)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (storage *Store) SetCollections(ctx context.Context, id string, collectionIDs []string) (Asset, error) {
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return Asset{}, err
	}
	defer transaction.Rollback(ctx)
	if err := transaction.QueryRow(ctx, "SELECT 1 FROM assets WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id).Scan(new(int)); err != nil {
		return Asset{}, databaseError(err)
	}
	if _, err := transaction.Exec(ctx, "DELETE FROM asset_collections WHERE asset_id=$1", id); err != nil {
		return Asset{}, err
	}
	if len(collectionIDs) > 0 {
		if _, err := transaction.Exec(ctx, `INSERT INTO asset_collections(asset_id, collection_id)
            SELECT $1::uuid, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, id, collectionIDs); err != nil {
			return Asset{}, databaseError(err)
		}
	}
	asset, err := getAsset(ctx, transaction, id)
	if err != nil {
		return Asset{}, err
	}
	return asset, transaction.Commit(ctx)
}

func (storage *Store) Trash(ctx context.Context, id string) error {
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer transaction.Rollback(ctx)
	result, err := transaction.Exec(ctx, `UPDATE assets SET deleted_at=COALESCE(deleted_at, now()),
        updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := transaction.Exec(ctx, "UPDATE shares SET revoked_at=COALESCE(revoked_at, now()) WHERE asset_id=$1", id); err != nil {
		return err
	}
	return transaction.Commit(ctx)
}

func (storage *Store) Restore(ctx context.Context, id string) (Asset, error) {
	result, err := storage.pool.Exec(ctx, "UPDATE assets SET deleted_at=NULL, updated_at=now() WHERE id=$1", id)
	if err != nil {
		return Asset{}, err
	}
	if result.RowsAffected() == 0 {
		return Asset{}, ErrNotFound
	}
	return storage.Get(ctx, id)
}

func (storage *Store) MakeCurrent(ctx context.Context, id, versionID string) (Asset, error) {
	result, err := storage.pool.Exec(ctx, `UPDATE assets SET current_version_id=$2, updated_at=now()
        WHERE id=$1 AND deleted_at IS NULL AND EXISTS(SELECT 1 FROM versions WHERE asset_id=$1 AND id=$2)`, id, versionID)
	if err != nil {
		return Asset{}, err
	}
	if result.RowsAffected() == 0 {
		return Asset{}, ErrNotFound
	}
	return storage.Get(ctx, id)
}

func (storage *Store) Export(ctx context.Context, destination io.Writer) error {
	transaction, err := storage.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer transaction.Rollback(ctx)
	encoder := json.NewEncoder(destination)
	var collections json.RawMessage
	if err := transaction.QueryRow(ctx, "SELECT COALESCE(jsonb_agg(c), '[]') FROM collections c").Scan(&collections); err != nil {
		return err
	}
	if err := encoder.Encode(map[string]any{"format": "axiomdam.metadata.v1", "collections": collections}); err != nil {
		return err
	}
	rows, err := transaction.Query(ctx, `SELECT jsonb_build_object(
        'asset', to_jsonb(a)-'search_document',
        'versions', (SELECT jsonb_agg(v ORDER BY v.number) FROM versions v WHERE v.asset_id=a.id),
		'collection_ids', COALESCE((SELECT jsonb_agg(ac.collection_id) FROM asset_collections ac WHERE ac.asset_id=a.id), '[]'),
		'relations', COALESCE((SELECT jsonb_agg(r ORDER BY r.id) FROM asset_relations r WHERE r.source_id=a.id), '[]')
    ) FROM assets a ORDER BY a.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var document json.RawMessage
		if err := rows.Scan(&document); err != nil {
			return err
		}
		if err := encoder.Encode(document); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return transaction.Commit(ctx)
}
