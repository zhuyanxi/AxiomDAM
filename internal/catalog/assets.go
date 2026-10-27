package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

const assetColumns = `a.id::text, a.title, a.description, a.tags, a.fields, a.favorite,
    a.created_at, a.updated_at, a.deleted_at,
    v.id::text, v.number, v.blob_ref, v.sha256, v.filename, v.mime_type, v.kind,
    v.size, v.thumbnail_ref, v.width, v.height, v.created_at,
    COALESCE((SELECT jsonb_agg(jsonb_build_object('id', c.id, 'name', c.name))
        FROM asset_collections ac JOIN collections c ON c.id=ac.collection_id
        WHERE ac.asset_id=a.id), '[]'::jsonb)`

type rowScanner interface {
	Scan(...any) error
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func scanAsset(row rowScanner) (Asset, error) {
	var asset Asset
	var fields, collections []byte
	version := &asset.CurrentVersion
	err := row.Scan(&asset.ID, &asset.Title, &asset.Description, &asset.Tags, &fields, &asset.Favorite,
		&asset.CreatedAt, &asset.UpdatedAt, &asset.DeletedAt,
		&version.ID, &version.Number, &version.BlobRef, &version.SHA256, &version.Filename,
		&version.MIMEType, &version.Kind, &version.Size, &version.ThumbnailRef,
		&version.Width, &version.Height, &version.CreatedAt, &collections)
	if err != nil {
		return Asset{}, databaseError(err)
	}
	if err := json.Unmarshal(fields, &asset.Fields); err != nil {
		return Asset{}, err
	}
	if err := json.Unmarshal(collections, &asset.Collections); err != nil {
		return Asset{}, err
	}
	version.HasThumbnail = version.ThumbnailRef != ""
	return asset, nil
}

func getAsset(ctx context.Context, query rowQuerier, id string) (Asset, error) {
	return scanAsset(query.QueryRow(ctx, "SELECT "+assetColumns+`
        FROM assets a JOIN versions v ON v.id=a.current_version_id WHERE a.id=$1`, id))
}

func (storage *Store) Get(ctx context.Context, id string) (Asset, error) {
	return getAsset(ctx, storage.pool, id)
}

func (storage *Store) Ingest(ctx context.Context, input IngestInput) (Asset, bool, error) {
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return Asset{}, false, err
	}
	defer transaction.Rollback(ctx)
	if _, err := transaction.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", input.SHA256); err != nil {
		return Asset{}, false, err
	}
	var existingID string
	err = transaction.QueryRow(ctx, "SELECT asset_id::text FROM versions WHERE sha256=$1", input.SHA256).Scan(&existingID)
	if err == nil {
		if input.VersionOf != "" && existingID != input.VersionOf {
			return Asset{}, false, ErrContentExists
		}
		if input.CollectionID != "" {
			if _, err := transaction.Exec(ctx, `INSERT INTO asset_collections(asset_id, collection_id)
                VALUES($1, $2) ON CONFLICT DO NOTHING`, existingID, input.CollectionID); err != nil {
				return Asset{}, false, databaseError(err)
			}
		}
		asset, err := getAsset(ctx, transaction, existingID)
		if err != nil {
			return Asset{}, false, err
		}
		return asset, true, transaction.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Asset{}, false, err
	}
	var assetID, versionID string
	if err := transaction.QueryRow(ctx, "SELECT gen_random_uuid()::text, gen_random_uuid()::text").Scan(&assetID, &versionID); err != nil {
		return Asset{}, false, err
	}
	number := 1
	if input.VersionOf == "" {
		title := strings.TrimSuffix(input.Filename, filepath.Ext(input.Filename))
		if strings.TrimSpace(title) == "" {
			title = input.Filename
		}
		if _, err := transaction.Exec(ctx, "INSERT INTO assets(id, title, current_version_id) VALUES($1, $2, $3)", assetID, title, versionID); err != nil {
			return Asset{}, false, databaseError(err)
		}
	} else {
		assetID = input.VersionOf
		if err := transaction.QueryRow(ctx, `SELECT 1 FROM assets WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, assetID).Scan(new(int)); err != nil {
			return Asset{}, false, databaseError(err)
		}
		if err := transaction.QueryRow(ctx, "SELECT COALESCE(MAX(number), 0)+1 FROM versions WHERE asset_id=$1", assetID).Scan(&number); err != nil {
			return Asset{}, false, err
		}
	}
	_, err = transaction.Exec(ctx, `INSERT INTO versions
        (id, asset_id, number, blob_ref, sha256, filename, mime_type, kind, size, thumbnail_ref, width, height)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		versionID, assetID, number, input.BlobRef, input.SHA256, input.Filename, input.MIMEType,
		input.Kind, input.Size, input.ThumbnailRef, input.Width, input.Height)
	if err != nil {
		return Asset{}, false, databaseError(err)
	}
	if _, err := transaction.Exec(ctx, "UPDATE assets SET current_version_id=$2, updated_at=now() WHERE id=$1", assetID, versionID); err != nil {
		return Asset{}, false, err
	}
	if input.CollectionID != "" {
		if _, err := transaction.Exec(ctx, "INSERT INTO asset_collections(asset_id, collection_id) VALUES($1, $2) ON CONFLICT DO NOTHING", assetID, input.CollectionID); err != nil {
			return Asset{}, false, databaseError(err)
		}
	}
	asset, err := getAsset(ctx, transaction, assetID)
	if err != nil {
		return Asset{}, false, err
	}
	return asset, false, transaction.Commit(ctx)
}

func (storage *Store) Update(ctx context.Context, id string, metadata Metadata) (Asset, error) {
	if err := metadata.Validate(); err != nil {
		return Asset{}, err
	}
	fields, err := json.Marshal(metadata.Fields)
	if err != nil {
		return Asset{}, err
	}
	result, err := storage.pool.Exec(ctx, `UPDATE assets SET title=$2, description=$3, tags=$4,
        fields=$5, favorite=$6, updated_at=now() WHERE id=$1 AND deleted_at IS NULL`,
		id, metadata.Title, metadata.Description, metadata.Tags, fields, metadata.Favorite)
	if err != nil {
		return Asset{}, err
	}
	if result.RowsAffected() == 0 {
		return Asset{}, ErrNotFound
	}
	return storage.Get(ctx, id)
}

const assetFilter = ` FROM assets a JOIN versions v ON v.id=a.current_version_id
    WHERE (a.deleted_at IS NOT NULL)=$1
    AND ($2='' OR a.search_document @@ websearch_to_tsquery('simple', $2)
        OR strpos(lower(a.title || ' ' || a.description || ' ' || v.filename || ' ' || array_to_string(a.tags, ' ')), lower($2)) > 0)
    AND ($3='' OR a.tags @> ARRAY[$3]::text[])
    AND ($4='' OR v.kind=$4)
    AND ($5='' OR EXISTS(SELECT 1 FROM asset_collections ac WHERE ac.asset_id=a.id AND ac.collection_id::text=$5))
    AND (NOT $6 OR a.favorite)
    AND ($7::timestamptz IS NULL OR a.created_at >= $7)
    AND ($8::timestamptz IS NULL OR a.created_at < $8)
	AND (NOT $9 OR EXISTS(SELECT 1 FROM shares s WHERE s.asset_id=a.id AND s.revoked_at IS NULL AND s.expires_at>now()))
	AND a.fields @> $10::jsonb`

func (storage *Store) List(ctx context.Context, filter Filter) (Page, error) {
	if filter.Limit < 1 || filter.Limit > 100 {
		filter.Limit = 60
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	order := "a.created_at DESC, a.id"
	switch filter.Sort {
	case "oldest":
		order = "a.created_at ASC, a.id"
	case "name":
		order = "lower(a.title), a.id"
	case "size":
		order = "v.size DESC, a.id"
	case "updated":
		order = "a.updated_at DESC, a.id"
	}
	if filter.Fields == nil {
		filter.Fields = map[string]string{}
	}
	fields, err := json.Marshal(filter.Fields)
	if err != nil {
		return Page{}, err
	}
	arguments := []any{filter.Trash, filter.Query, filter.Tag, filter.Kind, filter.Collection,
		filter.Favorite, filter.After, filter.Before, filter.Shared, string(fields)}
	page := Page{Items: []Asset{}, Limit: filter.Limit, Offset: filter.Offset}
	transaction, err := storage.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return page, err
	}
	defer transaction.Rollback(ctx)
	if err := transaction.QueryRow(ctx, "SELECT COUNT(*)"+assetFilter, arguments...).Scan(&page.Total); err != nil {
		return page, err
	}
	arguments = append(arguments, filter.Limit, filter.Offset)
	rows, err := transaction.Query(ctx, "SELECT "+assetColumns+assetFilter+" ORDER BY "+order+" LIMIT $11 OFFSET $12", arguments...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		asset, err := scanAsset(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, asset)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	return page, transaction.Commit(ctx)
}

func (storage *Store) Versions(ctx context.Context, id string) ([]Version, error) {
	rows, err := storage.pool.Query(ctx, `SELECT id::text, number, blob_ref, sha256, filename,
        mime_type, kind, size, thumbnail_ref, width, height, created_at
        FROM versions WHERE asset_id=$1 ORDER BY number DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []Version{}
	for rows.Next() {
		var version Version
		if err := rows.Scan(&version.ID, &version.Number, &version.BlobRef, &version.SHA256,
			&version.Filename, &version.MIMEType, &version.Kind, &version.Size, &version.ThumbnailRef,
			&version.Width, &version.Height, &version.CreatedAt); err != nil {
			return nil, err
		}
		version.HasThumbnail = version.ThumbnailRef != ""
		versions = append(versions, version)
	}
	return versions, rows.Err()
}
