package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"

	"perkeep.org/pkg/blob"
	"perkeep.org/pkg/blobserver"
	"perkeep.org/pkg/blobserver/localdisk"
	"perkeep.org/pkg/schema"
)

type File struct {
	Ref  string
	Hash string
	Size int64
}

type Store struct {
	disk *localdisk.DiskStorage
	root string
}

func New(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	disk, err := localdisk.New(root)
	if err != nil {
		return nil, err
	}
	return &Store{disk: disk, root: root}, nil
}

func (storage *Store) Bind(ctx context.Context, identity string, roots []string, initialize bool) error {
	path := filepath.Join(storage.root, ".axiomdam-catalog")
	content, err := os.ReadFile(path)
	if err == nil {
		if strings.TrimSpace(string(content)) != identity {
			return errors.New("data volume belongs to a different catalog")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !initialize {
		return errors.New("data volume is not bound; start the application once with the correct catalog before maintenance")
	}
	hasContent := false
	err = storage.disk.ListBlobRefs(ctx, func(blob.Ref) error { hasContent = true; return io.EOF })
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if hasContent && len(roots) == 0 {
		return errors.New("cannot bind a nonempty data volume to an empty catalog")
	}
	for _, root := range roots {
		reader, err := storage.Open(ctx, root)
		if err != nil {
			return fmt.Errorf("catalog file is missing from this volume: %w", err)
		}
		reader.Close()
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeError := fmt.Fprintln(file, identity)
	syncError := file.Sync()
	return errors.Join(writeError, syncError, file.Close())
}

func (storage *Store) Put(ctx context.Context, source io.Reader) (File, error) {
	reader := &meteredReader{ctx: ctx, source: source, digest: sha256.New()}
	reference, err := schema.WriteFileFromReader(ctx, storage.disk, "", reader)
	if err != nil {
		return File{}, err
	}
	return File{Ref: reference.String(), Hash: hex.EncodeToString(reader.digest.Sum(nil)), Size: reader.size}, nil
}

func (storage *Store) Open(ctx context.Context, reference string) (*schema.FileReader, error) {
	parsed, valid := blob.Parse(reference)
	if !valid {
		return nil, errors.New("invalid Perkeep file reference")
	}
	return schema.NewFileReader(ctx, storage.disk, parsed)
}

func (storage *Store) ListBlobRefs(ctx context.Context, visit func(string) error) error {
	return storage.disk.ListBlobRefs(ctx, func(reference blob.Ref) error {
		return visit(reference.String())
	})
}

func (storage *Store) FetchBlob(ctx context.Context, reference string) (io.ReadCloser, int64, error) {
	parsed, valid := blob.Parse(reference)
	if !valid {
		return nil, 0, errors.New("invalid Perkeep blob reference")
	}
	content, size, err := storage.disk.Fetch(ctx, parsed)
	if err != nil {
		return nil, 0, err
	}
	return content, int64(size), nil
}

func (storage *Store) ReceiveBlob(ctx context.Context, reference string, content io.Reader) error {
	parsed, valid := blob.Parse(reference)
	if !valid {
		return errors.New("invalid Perkeep blob reference")
	}
	_, err := blobserver.Receive(ctx, storage.disk, parsed, content)
	return err
}

type meteredReader struct {
	ctx    context.Context
	source io.Reader
	digest hash.Hash
	size   int64
}

func (reader *meteredReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	count, err := reader.source.Read(buffer)
	reader.size += int64(count)
	_, _ = reader.digest.Write(buffer[:count])
	return count, err
}
