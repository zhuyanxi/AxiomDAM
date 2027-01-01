package cloudsync

import (
	"context"
	"errors"
	"io"
	"time"
)

var ErrObjectNotFound = errors.New("S3 object not found")

type Settings struct {
	Enabled  bool   `json:"enabled"`
	Bucket   string `json:"bucket"`
	Region   string `json:"region"`
	Endpoint string `json:"endpoint,omitempty"`
	Prefix   string `json:"prefix"`
	Profile  string `json:"profile"`
	AutoSync bool   `json:"auto_sync"`
}

type Status struct {
	Enabled        bool      `json:"enabled"`
	Phase          string    `json:"phase"`
	Message        string    `json:"message"`
	LastSyncAt     time.Time `json:"last_sync_at"`
	LastError      string    `json:"last_error"`
	Generation     string    `json:"generation"`
	LocalRevision  int64     `json:"local_revision"`
	RemoteRevision int64     `json:"remote_revision"`
	Conflict       bool      `json:"conflict"`
	UploadBlobs    int       `json:"upload_blobs"`
	DownloadBlobs  int       `json:"download_blobs"`
}

type Manifest struct {
	SchemaVersion int       `json:"schema_version"`
	LibraryID     string    `json:"library_id"`
	Generation    string    `json:"generation"`
	Revision      int64     `json:"revision"`
	CatalogKey    string    `json:"catalog_key"`
	CatalogSHA256 string    `json:"catalog_sha256"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SyncState struct {
	Scope      string    `json:"scope"`
	LibraryID  string    `json:"library_id"`
	Generation string    `json:"generation"`
	Revision   int64     `json:"revision"`
	LastSyncAt time.Time `json:"last_sync_at"`
}

type Object struct {
	Body io.ReadCloser
	ETag string
	Size int64
}

type ObjectStore interface {
	HeadBucket(context.Context, string) error
	GetObject(context.Context, string, string) (Object, error)
	PutObject(context.Context, string, string, io.Reader, int64, string, string, string) (string, error)
	List(context.Context, string, string, func(string) error) error
}

type Result struct {
	Status Status
	Error  error
}
