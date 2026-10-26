package catalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"
)

func (storage *Store) CreateShare(ctx context.Context, assetID string, lifetime time.Duration) (Share, string, error) {
	if lifetime < 5*time.Minute || lifetime > 30*24*time.Hour {
		return Share{}, "", errors.New("share lifetime must be between 5 minutes and 30 days")
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Share{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return Share{}, "", err
	}
	defer transaction.Rollback(ctx)
	var versionID, title string
	var number int
	err = transaction.QueryRow(ctx, `SELECT a.current_version_id::text, a.title, v.number
        FROM assets a JOIN versions v ON v.id=a.current_version_id
        WHERE a.id=$1 AND a.deleted_at IS NULL FOR UPDATE OF a`, assetID).Scan(&versionID, &title, &number)
	if err != nil {
		return Share{}, "", databaseError(err)
	}
	share := Share{VersionID: versionID, VersionNumber: number}
	err = transaction.QueryRow(ctx, `INSERT INTO shares(asset_id, version_id, token_hash, title, expires_at)
        VALUES($1, $2, $3, $4, now()+($5 * interval '1 second'))
        RETURNING id::text, created_at, expires_at`, assetID, versionID, digest[:], title, lifetime.Seconds()).Scan(&share.ID, &share.CreatedAt, &share.ExpiresAt)
	if err != nil {
		return Share{}, "", err
	}
	return share, token, transaction.Commit(ctx)
}

func (storage *Store) Shares(ctx context.Context, assetID string) ([]Share, error) {
	rows, err := storage.pool.Query(ctx, `SELECT s.id::text, s.version_id::text, v.number, s.created_at, s.expires_at, s.revoked_at
        FROM shares s JOIN versions v ON v.id=s.version_id WHERE s.asset_id=$1 ORDER BY s.created_at DESC LIMIT 100`, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shares := []Share{}
	for rows.Next() {
		var share Share
		if err := rows.Scan(&share.ID, &share.VersionID, &share.VersionNumber, &share.CreatedAt, &share.ExpiresAt, &share.RevokedAt); err != nil {
			return nil, err
		}
		shares = append(shares, share)
	}
	return shares, rows.Err()
}

func (storage *Store) RevokeShare(ctx context.Context, assetID, shareID string) error {
	result, err := storage.pool.Exec(ctx, `UPDATE shares SET revoked_at=COALESCE(revoked_at, now())
        WHERE id=$1 AND asset_id=$2`, shareID, assetID)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (storage *Store) ResolveShare(ctx context.Context, token string) (PublicShare, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return PublicShare{}, ErrNotFound
	}
	digest := sha256.Sum256([]byte(token))
	var share PublicShare
	version := &share.Version
	err = storage.pool.QueryRow(ctx, `SELECT s.title, s.expires_at,
        v.id::text, v.number, v.blob_ref, v.sha256, v.filename, v.mime_type, v.kind, v.size,
        v.thumbnail_ref, v.width, v.height, v.created_at
        FROM shares s JOIN versions v ON v.id=s.version_id JOIN assets a ON a.id=s.asset_id
        WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now() AND a.deleted_at IS NULL`, digest[:]).Scan(
		&share.Title, &share.ExpiresAt, &version.ID, &version.Number, &version.BlobRef, &version.SHA256,
		&version.Filename, &version.MIMEType, &version.Kind, &version.Size, &version.ThumbnailRef,
		&version.Width, &version.Height, &version.CreatedAt)
	version.HasThumbnail = version.ThumbnailRef != ""
	return share, databaseError(err)
}
