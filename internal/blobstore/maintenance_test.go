package blobstore

import (
	"bytes"
	"io"
	"testing"
)

func TestGarbageCollectionRetainsSharedChunksAndThumbnails(t *testing.T) {
	storage, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte("shared content-addressed source\n"), 120000)
	retained, err := storage.Put(t.Context(), bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	thumbnail, err := storage.Put(t.Context(), bytes.NewBufferString("retained thumbnail"))
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := storage.Put(t.Context(), bytes.NewReader(append(append([]byte{}, content...), []byte("orphaned version")...)))
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{retained.Ref, thumbnail.Ref}
	garbage, err := storage.Unreferenced(t.Context(), roots)
	if err != nil || len(garbage.References) == 0 || garbage.Bytes == 0 {
		t.Fatalf("could not plan collection: %+v %v", garbage, err)
	}
	if reader, err := storage.Open(t.Context(), orphan.Ref); err != nil {
		t.Fatal("dry run deleted content:", err)
	} else {
		reader.Close()
	}
	if err := storage.Collect(t.Context(), garbage); err != nil {
		t.Fatal(err)
	}
	reader, err := storage.Open(t.Context(), retained.Ref)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || !bytes.Equal(actual, content) {
		t.Fatalf("shared chunks damaged: %v", err)
	}
	if reader, err := storage.Open(t.Context(), orphan.Ref); err == nil {
		reader.Close()
		t.Fatal("orphan schema was retained")
	}
	if _, err := storage.Unreferenced(t.Context(), []string{"invalid-root"}); err == nil {
		t.Fatal("incomplete mark was accepted")
	}
	remaining, err := storage.Unreferenced(t.Context(), roots)
	if err != nil || len(remaining.References) != 0 {
		t.Fatalf("unexpected remaining garbage: %+v %v", remaining, err)
	}
}

func TestCapacityThresholds(t *testing.T) {
	capacity := Capacity{AvailableBytes: 10 << 30, AvailableFiles: 10000, UsedPercent: 80}
	if capacity.Classify(1<<30, 512<<20, 85).State != "ok" {
		t.Fatal("healthy capacity was rejected")
	}
	capacity.UsedPercent = 90
	if capacity.Classify(1<<30, 512<<20, 85).State != "warning" {
		t.Fatal("high usage was not reported")
	}
	capacity.AvailableBytes = (1 << 30) + 3*(512<<20)
	if capacity.Classify(1<<30, 512<<20, 85).State != "critical" {
		t.Fatal("temporary and stored upload copies were not reserved")
	}
	capacity.AvailableBytes = 1 << 30
	if capacity.Classify(1<<30, 512<<20, 85).State != "critical" {
		t.Fatal("upload reserve was not protected")
	}
	storage, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	actual, err := storage.Capacity()
	if err != nil || actual.TotalBytes == 0 || actual.AvailableBytes > actual.TotalBytes {
		t.Fatalf("invalid filesystem capacity: %+v %v", actual, err)
	}
}
