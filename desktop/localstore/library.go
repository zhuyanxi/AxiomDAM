package localstore

import (
	"context"
	"strings"
	"time"
)

func (store *Store) Library(ctx context.Context) (Library, error) {
	library := Library{
		Kinds:       map[string]int{},
		Tags:        []TagCount{},
		FieldFacets: []FieldFacet{},
		Collections: []Collection{},
	}
	err := store.db.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE deleted_at IS NULL),
		COUNT(*) FILTER (WHERE deleted_at IS NULL AND favorite=1),
		COUNT(*) FILTER (WHERE deleted_at IS NOT NULL),
		(SELECT COUNT(*) FROM versions),
		COALESCE((SELECT SUM(size) FROM versions), 0),
		COUNT(*) FILTER (WHERE deleted_at IS NULL AND EXISTS(
			SELECT 1 FROM shares s WHERE s.asset_id=assets.id AND s.revoked_at IS NULL AND s.expires_at>?))
		FROM assets`, timestamp(time.Now())).Scan(
		&library.AssetCount, &library.FavoriteCount, &library.TrashCount,
		&library.VersionCount, &library.OriginalBytes, &library.SharedCount)
	if err != nil {
		return library, err
	}
	rows, err := store.db.QueryContext(ctx, `SELECT v.kind, COUNT(*) FROM assets a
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
	if err := rows.Err(); err != nil {
		rows.Close()
		return library, err
	}
	rows.Close()
	rows, err = store.db.QueryContext(ctx, `SELECT tag.value, COUNT(*) FROM assets a,
		json_each(a.tags) AS tag WHERE a.deleted_at IS NULL
		GROUP BY tag.value ORDER BY COUNT(*) DESC, tag.value LIMIT 60`)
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
	if err := rows.Err(); err != nil {
		rows.Close()
		return library, err
	}
	rows.Close()
	rows, err = store.db.QueryContext(ctx, `WITH grouped AS (
			SELECT entry.key AS key, entry.value AS value, COUNT(*) AS value_count
			FROM assets a, json_each(a.fields) AS entry
			WHERE a.deleted_at IS NULL GROUP BY entry.key, entry.value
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
	if err := rows.Err(); err != nil {
		rows.Close()
		return library, err
	}
	rows.Close()
	rows, err = store.db.QueryContext(ctx, `SELECT c.id, c.name, COUNT(a.id) FROM collections c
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

func (store *Store) CreateCollection(ctx context.Context, name string) (Collection, error) {
	name = strings.TrimSpace(name)
	if length := len([]rune(name)); length < 1 || length > 100 {
		return Collection{}, ErrConflict
	}
	id, err := newID()
	if err != nil {
		return Collection{}, err
	}
	store.writes.Lock()
	defer store.writes.Unlock()
	var collection Collection
	err = store.db.QueryRowContext(ctx, `INSERT INTO collections(id, name, created_at)
		VALUES(?, ?, ?) RETURNING id, name`, id, name, timestamp(time.Now())).Scan(&collection.ID, &collection.Name)
	return collection, databaseError(err)
}

func (store *Store) DeleteCollection(ctx context.Context, id string) error {
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, "DELETE FROM collections WHERE id=?", id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	return nil
}

func (store *Store) SetCollections(ctx context.Context, id string, collectionIDs []string) (Asset, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Asset{}, err
	}
	defer transaction.Rollback()
	if err := transaction.QueryRowContext(ctx, "SELECT 1 FROM assets WHERE id=? AND deleted_at IS NULL", id).Scan(new(int)); err != nil {
		return Asset{}, databaseError(err)
	}
	if _, err := transaction.ExecContext(ctx, "DELETE FROM asset_collections WHERE asset_id=?", id); err != nil {
		return Asset{}, err
	}
	for _, collectionID := range collectionIDs {
		if _, err := transaction.ExecContext(ctx, `INSERT INTO asset_collections(asset_id, collection_id)
			VALUES(?, ?) ON CONFLICT DO NOTHING`, id, collectionID); err != nil {
			return Asset{}, databaseError(err)
		}
	}
	asset, err := getAsset(ctx, transaction, id)
	if err != nil {
		return Asset{}, err
	}
	return asset, transaction.Commit()
}
