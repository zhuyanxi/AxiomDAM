package localstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const assetColumns = `a.id, a.title, a.description, a.tags, a.fields, a.favorite,
	a.created_at, a.updated_at, a.deleted_at,
	v.id, v.number, v.blob_ref, v.sha256, v.filename, v.mime_type, v.kind,
	v.size, v.thumbnail_ref, v.width, v.height, v.created_at,
	COALESCE((SELECT json_group_array(json_object('id', c.id, 'name', c.name))
		FROM asset_collections ac JOIN collections c ON c.id=ac.collection_id
		WHERE ac.asset_id=a.id), '[]')`

type rowScanner interface {
	Scan(...any) error
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanAsset(row rowScanner) (Asset, error) {
	var asset Asset
	var tags, fields, collections []byte
	var deleted sql.NullString
	var created, updated, versionCreated string
	version := &asset.CurrentVersion
	err := row.Scan(&asset.ID, &asset.Title, &asset.Description, &tags, &fields, &asset.Favorite,
		&created, &updated, &deleted,
		&version.ID, &version.Number, &version.BlobRef, &version.SHA256, &version.Filename,
		&version.MIMEType, &version.Kind, &version.Size, &version.ThumbnailRef,
		&version.Width, &version.Height, &versionCreated, &collections)
	if err != nil {
		return Asset{}, databaseError(err)
	}
	if err := json.Unmarshal(tags, &asset.Tags); err != nil {
		return Asset{}, err
	}
	if err := json.Unmarshal(fields, &asset.Fields); err != nil {
		return Asset{}, err
	}
	if err := json.Unmarshal(collections, &asset.Collections); err != nil {
		return Asset{}, err
	}
	if asset.Tags == nil {
		asset.Tags = []string{}
	}
	if asset.Fields == nil {
		asset.Fields = map[string]string{}
	}
	if asset.Collections == nil {
		asset.Collections = []Collection{}
	}
	asset.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Asset{}, err
	}
	asset.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return Asset{}, err
	}
	asset.DeletedAt = parseTimestamp(deleted)
	version.CreatedAt, err = time.Parse(time.RFC3339Nano, versionCreated)
	if err != nil {
		return Asset{}, err
	}
	version.HasThumbnail = version.ThumbnailRef != ""
	return asset, nil
}

func getAsset(ctx context.Context, query rowQuerier, id string) (Asset, error) {
	return scanAsset(query.QueryRowContext(ctx, `SELECT `+assetColumns+`
		FROM assets a JOIN versions v ON v.id=a.current_version_id WHERE a.id=?`, id))
}

func (store *Store) Get(ctx context.Context, id string) (Asset, error) {
	return getAsset(ctx, store.db, id)
}

func (store *Store) Ingest(ctx context.Context, input IngestInput) (Asset, bool, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Asset{}, false, err
	}
	defer transaction.Rollback()
	var existingID string
	err = transaction.QueryRowContext(ctx, "SELECT asset_id FROM versions WHERE sha256=?", input.SHA256).Scan(&existingID)
	if err == nil {
		if input.VersionOf != "" && existingID != input.VersionOf {
			return Asset{}, false, ErrContentExists
		}
		if input.CollectionID != "" {
			if _, err := transaction.ExecContext(ctx, `INSERT INTO asset_collections(asset_id, collection_id)
				VALUES(?, ?) ON CONFLICT DO NOTHING`, existingID, input.CollectionID); err != nil {
				return Asset{}, false, databaseError(err)
			}
		}
		asset, err := getAsset(ctx, transaction, existingID)
		if err != nil {
			return Asset{}, false, err
		}
		if err := transaction.Commit(); err != nil {
			return Asset{}, false, err
		}
		return asset, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Asset{}, false, err
	}
	assetID, err := newID()
	if err != nil {
		return Asset{}, false, err
	}
	versionID, err := newID()
	if err != nil {
		return Asset{}, false, err
	}
	now := timestamp(time.Now())
	number := 1
	if input.VersionOf == "" {
		title := strings.TrimSuffix(filepath.Base(input.Filename), filepath.Ext(input.Filename))
		if strings.TrimSpace(title) == "" {
			title = input.Filename
		}
		if _, err := transaction.ExecContext(ctx, `INSERT INTO assets
			(id, title, current_version_id, created_at, updated_at) VALUES(?, ?, ?, ?, ?)`,
			assetID, title, versionID, now, now); err != nil {
			return Asset{}, false, databaseError(err)
		}
	} else {
		assetID = input.VersionOf
		if err := transaction.QueryRowContext(ctx, `SELECT 1 FROM assets
			WHERE id=? AND deleted_at IS NULL`, assetID).Scan(new(int)); err != nil {
			return Asset{}, false, databaseError(err)
		}
		if err := transaction.QueryRowContext(ctx, "SELECT COALESCE(MAX(number), 0)+1 FROM versions WHERE asset_id=?", assetID).Scan(&number); err != nil {
			return Asset{}, false, err
		}
	}
	if _, err := transaction.ExecContext(ctx, `INSERT INTO versions
		(id, asset_id, number, blob_ref, sha256, filename, mime_type, kind, size,
		 thumbnail_ref, width, height, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		versionID, assetID, number, input.BlobRef, input.SHA256, input.Filename,
		input.MIMEType, input.Kind, input.Size, input.ThumbnailRef, input.Width, input.Height, now); err != nil {
		return Asset{}, false, databaseError(err)
	}
	if _, err := transaction.ExecContext(ctx, "UPDATE assets SET current_version_id=?, updated_at=? WHERE id=?", versionID, now, assetID); err != nil {
		return Asset{}, false, err
	}
	if input.CollectionID != "" {
		if _, err := transaction.ExecContext(ctx, "INSERT INTO asset_collections(asset_id, collection_id) VALUES(?, ?) ON CONFLICT DO NOTHING", assetID, input.CollectionID); err != nil {
			return Asset{}, false, databaseError(err)
		}
	}
	asset, err := getAsset(ctx, transaction, assetID)
	if err != nil {
		return Asset{}, false, err
	}
	if err := transaction.Commit(); err != nil {
		return Asset{}, false, databaseError(err)
	}
	return asset, false, nil
}

func (store *Store) Update(ctx context.Context, id string, metadata Metadata) (Asset, error) {
	if err := metadata.Validate(); err != nil {
		return Asset{}, err
	}
	tags, err := json.Marshal(metadata.Tags)
	if err != nil {
		return Asset{}, err
	}
	fields, err := json.Marshal(metadata.Fields)
	if err != nil {
		return Asset{}, err
	}
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, `UPDATE assets SET title=?, description=?, tags=?,
		fields=?, favorite=?, updated_at=? WHERE id=? AND deleted_at IS NULL`,
		idValue(metadata.Title), metadata.Description, string(tags), string(fields), metadata.Favorite, timestamp(time.Now()), id)
	if err != nil {
		return Asset{}, databaseError(err)
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return Asset{}, ErrNotFound
	}
	return store.Get(ctx, id)
}

func idValue(value string) string { return value }

func (store *Store) List(ctx context.Context, filter Filter) (Page, error) {
	if filter.Limit < 1 || filter.Limit > 100 {
		filter.Limit = 60
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	conditions := []string{"(a.deleted_at IS NOT NULL)=?"}
	arguments := []any{filter.Trash}
	add := func(condition string, values ...any) {
		conditions = append(conditions, condition)
		arguments = append(arguments, values...)
	}
	if filter.Query != "" {
		add(`instr(lower(a.title || ' ' || a.description || ' ' || v.filename || ' ' ||
			COALESCE((SELECT group_concat(value, ' ') FROM json_each(a.tags)), '')), lower(?))>0`, filter.Query)
	}
	if filter.Tag != "" {
		add("EXISTS(SELECT 1 FROM json_each(a.tags) WHERE value=?)", filter.Tag)
	}
	if filter.Kind != "" {
		add("v.kind=?", filter.Kind)
	}
	if filter.Collection != "" {
		add("EXISTS(SELECT 1 FROM asset_collections ac WHERE ac.asset_id=a.id AND ac.collection_id=?)", filter.Collection)
	}
	if filter.Favorite {
		add("a.favorite=1")
	}
	if filter.After != nil {
		add("a.created_at>=?", timestamp(*filter.After))
	}
	if filter.Before != nil {
		add("a.created_at<?", timestamp(*filter.Before))
	}
	if filter.Shared {
		add("EXISTS(SELECT 1 FROM shares s WHERE s.asset_id=a.id AND s.revoked_at IS NULL AND s.expires_at>?)", timestamp(time.Now()))
	}
	for key, value := range filter.Fields {
		add("EXISTS(SELECT 1 FROM json_each(a.fields) f WHERE f.key=? AND f.value=?)", key, value)
	}
	where := " WHERE " + strings.Join(conditions, " AND ")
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
	transaction, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer transaction.Rollback()
	page := Page{Items: []Asset{}, Limit: filter.Limit, Offset: filter.Offset}
	if err := transaction.QueryRowContext(ctx, "SELECT COUNT(*) FROM assets a JOIN versions v ON v.id=a.current_version_id"+where, arguments...).Scan(&page.Total); err != nil {
		return page, err
	}
	arguments = append(arguments, filter.Limit, filter.Offset)
	rows, err := transaction.QueryContext(ctx, "SELECT "+assetColumns+" FROM assets a JOIN versions v ON v.id=a.current_version_id"+where+
		" ORDER BY "+order+" LIMIT ? OFFSET ?", arguments...)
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
	return page, transaction.Commit()
}

func (store *Store) Versions(ctx context.Context, id string) ([]Version, error) {
	if _, err := store.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := store.db.QueryContext(ctx, `SELECT id, number, blob_ref, sha256, filename,
		mime_type, kind, size, thumbnail_ref, width, height, created_at
		FROM versions WHERE asset_id=? ORDER BY number DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []Version{}
	for rows.Next() {
		var version Version
		var created string
		if err := rows.Scan(&version.ID, &version.Number, &version.BlobRef, &version.SHA256,
			&version.Filename, &version.MIMEType, &version.Kind, &version.Size,
			&version.ThumbnailRef, &version.Width, &version.Height, &created); err != nil {
			return nil, err
		}
		version.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		version.HasThumbnail = version.ThumbnailRef != ""
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func (store *Store) MakeCurrent(ctx context.Context, id, versionID string) (Asset, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, `UPDATE assets SET current_version_id=?, updated_at=?
		WHERE id=? AND deleted_at IS NULL AND EXISTS(SELECT 1 FROM versions WHERE asset_id=? AND id=?)`,
		versionID, timestamp(time.Now()), id, id, versionID)
	if err != nil {
		return Asset{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return Asset{}, ErrNotFound
	}
	return store.Get(ctx, id)
}

func (store *Store) Trash(ctx context.Context, id string) error {
	store.writes.Lock()
	defer store.writes.Unlock()
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	now := timestamp(time.Now())
	result, err := transaction.ExecContext(ctx, "UPDATE assets SET deleted_at=COALESCE(deleted_at, ?), updated_at=? WHERE id=?", now, now, id)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	if _, err := transaction.ExecContext(ctx, "UPDATE shares SET revoked_at=COALESCE(revoked_at, ?) WHERE asset_id=?", now, id); err != nil {
		return err
	}
	return transaction.Commit()
}

func (store *Store) Restore(ctx context.Context, id string) (Asset, error) {
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, "UPDATE assets SET deleted_at=NULL, updated_at=? WHERE id=?", timestamp(time.Now()), id)
	if err != nil {
		return Asset{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return Asset{}, ErrNotFound
	}
	return store.Get(ctx, id)
}
