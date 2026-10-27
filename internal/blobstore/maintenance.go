package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"

	"perkeep.org/pkg/blob"
	"perkeep.org/pkg/schema"
)

type Garbage struct {
	References []string `json:"references"`
	Bytes      int64    `json:"bytes"`
	Retained   int      `json:"retained_blobs"`
}

func (storage *Store) Unreferenced(ctx context.Context, roots []string) (Garbage, error) {
	retained := make(map[blob.Ref]bool)
	for _, root := range roots {
		reader, err := storage.Open(ctx, root)
		if err != nil {
			return Garbage{}, fmt.Errorf("cannot mark retained file: %w", err)
		}
		err = reader.ForeachChunk(ctx, func(path []blob.Ref, part schema.BytesPart) error {
			for _, reference := range path {
				retained[reference] = true
			}
			if part.BlobRef.Valid() {
				retained[part.BlobRef] = true
			}
			return nil
		})
		reader.Close()
		if err != nil {
			return Garbage{}, err
		}
		parsed, _ := blob.Parse(root)
		retained[parsed] = true
	}
	for reference := range retained {
		reader, _, err := storage.disk.Fetch(ctx, reference)
		if err != nil {
			return Garbage{}, fmt.Errorf("retained blob is unavailable: %w", err)
		}
		digest := reference.Hash()
		_, copyError := io.Copy(digest, &contextReader{ctx: ctx, source: reader})
		closeError := reader.Close()
		if err := errors.Join(copyError, closeError); err != nil {
			return Garbage{}, err
		}
		if !reference.HashMatches(digest) {
			return Garbage{}, errors.New("retained blob checksum mismatch; refusing to collect")
		}
	}
	garbage := Garbage{References: []string{}, Retained: len(retained)}
	after := ""
	for {
		entries := make(chan blob.SizedRef, 128)
		finished := make(chan error, 1)
		go func() { finished <- storage.disk.EnumerateBlobs(ctx, entries, after, 1000) }()
		count := 0
		for entry := range entries {
			count++
			after = entry.Ref.String()
			if !retained[entry.Ref] {
				garbage.References = append(garbage.References, after)
				garbage.Bytes += int64(entry.Size)
			}
		}
		if err := <-finished; err != nil {
			return Garbage{}, err
		}
		if count < 1000 {
			return garbage, nil
		}
	}
}

func (storage *Store) Collect(ctx context.Context, garbage Garbage) error {
	for offset := 0; offset < len(garbage.References); offset += 100 {
		references := make([]blob.Ref, 0, 100)
		for _, value := range garbage.References[offset:min(offset+100, len(garbage.References))] {
			reference, valid := blob.Parse(value)
			if !valid {
				return errors.New("invalid garbage reference")
			}
			references = append(references, reference)
		}
		if err := storage.disk.RemoveBlobs(ctx, references); err != nil {
			return err
		}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	source io.Reader
}

func (reader *contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.source.Read(buffer)
}
