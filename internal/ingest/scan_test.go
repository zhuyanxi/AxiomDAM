package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanIsStableSkipsSymlinksAndKeepsDryRunReadOnly(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	state := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(source, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "z.txt"), []byte("z"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "nested", "a.txt"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(source, "linked.txt")); err != nil {
		t.Skip("symbolic links are unavailable")
	}
	root, files, err := Scan(t.Context(), source, state)
	if err != nil {
		t.Fatal(err)
	}
	if root == "" || len(files) != 2 || files[0].Relative != "nested/a.txt" || files[1].Relative != "z.txt" {
		t.Fatalf("unstable or unsafe scan: root=%q files=%+v", root, files)
	}
	var output strings.Builder
	summary, err := Run(t.Context(), Options{Source: source, StateDir: filepath.Join(base, "dry-state"), DryRun: true}, &output)
	if err != nil || summary.Scanned != 2 {
		t.Fatalf("dry run failed: %+v %v", summary, err)
	}
	if _, err := os.Stat(filepath.Join(base, "dry-state")); !os.IsNotExist(err) {
		t.Fatal("dry run created checkpoint state")
	}
	if _, _, err := Scan(t.Context(), source, filepath.Join(source, "checkpoints")); err == nil {
		t.Fatal("checkpoint inside source was accepted")
	}
}

func TestCheckpointRecoveryAndIdentity(t *testing.T) {
	directory := t.TempDir()
	identity := checkpointHeader{Source: "/source", APIURL: "http://localhost:8080", LibraryID: "library-a", CollectionID: "collection-a"}
	state, err := openCheckpoint(directory, identity)
	if err != nil {
		t.Fatal(err)
	}
	record := checkpointRecord{Path: "nested/art.png", Size: 42, ModTime: 123, SHA256: strings.Repeat("a", 64), AssetID: "asset-a"}
	if err := state.Append(record); err != nil {
		t.Fatal(err)
	}
	state.Close()
	file, err := os.OpenFile(filepath.Join(directory, "checkpoint.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"type":"file","path":"partial`); err != nil {
		t.Fatal(err)
	}
	file.Close()
	state, err = openCheckpoint(directory, identity)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if len(state.Entries) != 1 || state.Entries[record.Path].AssetID != record.AssetID {
		t.Fatalf("checkpoint recovery lost committed records: %+v", state.Entries)
	}
	info, err := state.file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("checkpoint did not truncate the incomplete tail")
	}
	state.Close()
	identity.LibraryID = "library-b"
	if _, err := openCheckpoint(directory, identity); err == nil {
		t.Fatal("checkpoint was reused for a different library")
	}
}
