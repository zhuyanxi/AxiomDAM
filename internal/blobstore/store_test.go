package blobstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestChunkedRoundTripAndDeduplication(t *testing.T) {
	root := t.TempDir()
	storage, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte("creator assets need durable content addressing\n"), 100000)
	first, err := storage.Put(t.Context(), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	if first.Hash != hex.EncodeToString(digest[:]) || first.Size != int64(len(content)) {
		t.Fatalf("incorrect file identity: %+v", first)
	}
	before := countFiles(t, root)
	second, err := storage.Put(t.Context(), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if first != second || countFiles(t, root) != before {
		t.Fatal("reupload created new content")
	}
	reopened, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := reopened.Open(t.Context(), first.Ref)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	actual, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(actual, content) {
		t.Fatalf("round trip failed: %v", err)
	}
	offset := int64(1048500)
	if _, err := reader.Seek(offset, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	segment := make([]byte, 2048)
	if _, err := io.ReadFull(reader, segment); err != nil || !bytes.Equal(segment, content[offset:offset+2048]) {
		t.Fatalf("cross-chunk range read failed: %v", err)
	}
}

func TestEmptyAndCancelledInput(t *testing.T) {
	storage, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file, err := storage.Put(t.Context(), bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := storage.Open(t.Context(), file.Ref)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	content, err := io.ReadAll(reader)
	if err != nil || len(content) != 0 {
		t.Fatal("empty file was not preserved")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := storage.Put(ctx, bytes.NewBufferString("cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := storage.Open(t.Context(), "../../etc/passwd"); err == nil {
		t.Fatal("accepted an invalid content reference")
	}
}

func countFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			count++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestStoreBinding(t *testing.T) {
	storage, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Bind(t.Context(), "first-catalog", nil, false); err == nil {
		t.Fatal("unbound maintenance was permitted")
	}
	if err := storage.Bind(t.Context(), "first-catalog", nil, true); err != nil {
		t.Fatal(err)
	}
	if err := storage.Bind(t.Context(), "other-catalog", nil, false); err == nil {
		t.Fatal("mismatched catalog was permitted")
	}
	if err := storage.Bind(t.Context(), "first-catalog", nil, false); err != nil {
		t.Fatal(err)
	}
	unbound, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file, err := unbound.Put(t.Context(), bytes.NewBufferString("retained original"))
	if err != nil {
		t.Fatal(err)
	}
	if err := unbound.Bind(t.Context(), "empty-catalog", nil, true); err == nil {
		t.Fatal("nonempty volume was bound to an empty catalog")
	}
	if err := unbound.Bind(t.Context(), "existing-catalog", []string{file.Ref}, true); err != nil {
		t.Fatal(err)
	}
}
