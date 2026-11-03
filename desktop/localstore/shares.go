package localstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

func (store *Store) CreateShare(ctx context.Context, assetID string, lifetime time.Duration) (Share, string, error) {
	if lifetime < time.Hour || lifetime > 30*24*time.Hour {
		return Share{}, "", errors.New("share lifetime must be 1 to 720 hours")
	}
	store.writes.Lock()
	defer store.writes.Unlock()
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Share{}, "", err
	}
	defer transaction.Rollback()
	var versionID, title string
	var number int
	err = transaction.QueryRowContext(ctx, `SELECT a.current_version_id, a.title, v.number
		FROM assets a JOIN versions v ON v.id=a.current_version_id
		WHERE a.id=? AND a.deleted_at IS NULL`, assetID).Scan(&versionID, &title, &number)
	if err != nil {
		return Share{}, "", databaseError(err)
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Share{}, "", err
	}
	id, err := newID()
	if err != nil {
		return Share{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	created := time.Now().UTC()
	expires := created.Add(lifetime)
	_, err = transaction.ExecContext(ctx, `INSERT INTO shares
		(id, asset_id, version_id, token_hash, title, created_at, expires_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		id, assetID, versionID, digest[:], title, timestamp(created), timestamp(expires))
	if err != nil {
		return Share{}, "", err
	}
	share := Share{ID: id, VersionID: versionID, VersionNumber: number, CreatedAt: created, ExpiresAt: expires}
	return share, token, transaction.Commit()
}

func (store *Store) Shares(ctx context.Context, assetID string) ([]Share, error) {
	if _, err := store.Get(ctx, assetID); err != nil {
		return nil, err
	}
	rows, err := store.db.QueryContext(ctx, `SELECT s.id, s.version_id, v.number,
		s.created_at, s.expires_at, s.revoked_at FROM shares s
		JOIN versions v ON v.id=s.version_id WHERE s.asset_id=?
		ORDER BY s.created_at DESC LIMIT 100`, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shares := []Share{}
	for rows.Next() {
		var share Share
		var created, expires string
		var revoked sql.NullString
		if err := rows.Scan(&share.ID, &share.VersionID, &share.VersionNumber, &created, &expires, &revoked); err != nil {
			return nil, err
		}
		share.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		share.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
		if err != nil {
			return nil, err
		}
		share.RevokedAt = parseTimestamp(revoked)
		shares = append(shares, share)
	}
	return shares, rows.Err()
}

func (store *Store) RevokeShare(ctx context.Context, assetID, shareID string) error {
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, `UPDATE shares SET revoked_at=COALESCE(revoked_at, ?)
		WHERE id=? AND asset_id=?`, timestamp(time.Now()), shareID, assetID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	return nil
}

func (store *Store) ResolveShare(ctx context.Context, token string) (PublicShare, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return PublicShare{}, ErrNotFound
	}
	digest := sha256.Sum256([]byte(token))
	var share PublicShare
	version := &share.Version
	var created, expires string
	err = store.db.QueryRowContext(ctx, `SELECT s.title, s.expires_at,
		v.id, v.number, v.blob_ref, v.sha256, v.filename, v.mime_type, v.kind, v.size,
		v.thumbnail_ref, v.width, v.height, v.created_at
		FROM shares s JOIN versions v ON v.id=s.version_id JOIN assets a ON a.id=s.asset_id
		WHERE s.token_hash=? AND s.revoked_at IS NULL AND s.expires_at>? AND a.deleted_at IS NULL`,
		digest[:], timestamp(time.Now())).Scan(&share.Title, &expires,
		&version.ID, &version.Number, &version.BlobRef, &version.SHA256,
		&version.Filename, &version.MIMEType, &version.Kind, &version.Size,
		&version.ThumbnailRef, &version.Width, &version.Height, &created)
	if err != nil {
		return PublicShare{}, databaseError(err)
	}
	share.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return PublicShare{}, err
	}
	version.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return PublicShare{}, err
	}
	version.HasThumbnail = version.ThumbnailRef != ""
	return share, nil
}
