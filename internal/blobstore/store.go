package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"

	"perkeep.org/pkg/blob"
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
}

func New(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	disk, err := localdisk.New(root)
	if err != nil {
		return nil, err
	}
	return &Store{disk: disk}, nil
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
