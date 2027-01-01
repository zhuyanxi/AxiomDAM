package main

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// heavyFileSize is the sparse file the heavy test versions: 2.5 GiB, large
// enough that a buffered pipeline would be obvious.
const heavyFileSize int64 = 5 << 29

// heavyRequiredFreeBytes is the free space the heavy test wants on the
// temporary volume before it creates its sparse file and imports it.
const heavyRequiredFreeBytes uint64 = 8 << 30

// heavyFileDescription is how the logs and failure messages describe the file.
const heavyFileDescription = "2.5 GiB"

// heavyBandSize is the size of the small non-zero bands written into the
// sparse file, so the file's chunks are unique enough to survive deduplication
// and the second version really differs.
const heavyBandSize = 4096

// TestWorkspaceLargeFileVersion versions a 2.5 GiB sparse file through the
// real workspace watcher, catalog and blob store. It is skipped unless
// AXIOMDAM_WORKSPACE_HEAVY=1, and when the temporary volume is too small.
//
// Run it with a TMPDIR on a large volume:
//
//	TMPDIR=/path/on/a/big/volume/axiomdam-hv AXIOMDAM_WORKSPACE_HEAVY=1 \
//		go test ./ -run TestWorkspaceLargeFileVersion -timeout 25m -v
func TestWorkspaceLargeFileVersion(t *testing.T) {
	if os.Getenv("AXIOMDAM_WORKSPACE_HEAVY") != "1" {
		t.Skip("set AXIOMDAM_WORKSPACE_HEAVY=1 to run the 2.5 GiB workspace version test")
	}
	env := newWorkspaceTestEnv(t)
	ctx := env.ctx

	capacity, err := env.service.blobs.Capacity()
	if err != nil {
		t.Fatalf("check the free space of the temporary volume: %v", err)
	}
	if capacity.AvailableBytes < heavyRequiredFreeBytes {
		t.Skipf("the temporary volume has %s free; the heavy test needs %s",
			humanBytes(int64(capacity.AvailableBytes)), humanBytes(int64(heavyRequiredFreeBytes)))
	}

	workspaceDirectory := t.TempDir()
	largePath := filepath.Join(workspaceDirectory, "large.bin")
	middleOffset := heavyFileSize / 2
	firstBand := heavyBand(1)
	initialMiddleBand := heavyBand(2)

	createStart := time.Now()
	createHeavyFile(t, largePath, heavyFileSize, firstBand, initialMiddleBand, middleOffset)
	t.Logf("created a %d-byte (%s) sparse file at %s in %s", heavyFileSize, heavyFileDescription, largePath, time.Since(createStart))

	createWorkspaceStart := time.Now()
	created, err := env.api.CreateWorkspace(ctx, "Large", workspaceDirectory)
	if err != nil {
		t.Fatalf("create the workspace: %v", err)
	}
	firstVersionStart := time.Now()
	env.waitWithin(10*time.Minute, "the 2.5 GiB file to be indexed as version 1", func() bool {
		entry, ok := env.tryEntries(created.ID)["large.bin"]
		return ok && entry.Size == heavyFileSize &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 1 &&
			entry.SHA256 != ""
	})
	firstVersionElapsed := time.Since(firstVersionStart)
	entry := env.entries(created.ID)["large.bin"]
	assetID := entry.AssetID
	versions := env.versions(assetID)
	if len(versions) != 1 {
		t.Fatalf("new file has %d versions, want 1", len(versions))
	}
	if versions[0].Number != 1 || versions[0].Size != heavyFileSize {
		t.Fatalf("first version = number %d, %s; want number 1, %s",
			versions[0].Number, humanBytes(versions[0].Size), humanBytes(heavyFileSize))
	}
	asset, err := env.api.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("read the indexed asset: %v", err)
	}
	if asset.CurrentVersion.Size != heavyFileSize || asset.CurrentVersion.Number != 1 {
		t.Fatalf("indexed asset current version = %+v", asset.CurrentVersion)
	}
	if got := readVersionRange(t, env, versions[0], 0, heavyBandSize); !bytes.Equal(got, firstBand) {
		t.Fatal("the first version does not contain the band written at its start")
	}
	t.Logf("indexed the first %s version in %s (workspace created in %s)",
		heavyFileDescription, firstVersionElapsed, time.Since(createWorkspaceStart))

	// Change one 4 KiB band in the middle of the file and give it a new
	// modification time; the watcher must notice the new content hash.
	modifiedBand := heavyBand(3)
	modifyStart := time.Now()
	modifyHeavyBand(t, largePath, middleOffset, modifiedBand)
	t.Logf("rewrote the %d KiB band at offset %d in %s", heavyBandSize/1024, middleOffset, time.Since(modifyStart))

	secondVersionStart := time.Now()
	env.waitWithin(10*time.Minute, "the modified 2.5 GiB file to be imported as version 2", func() bool {
		return len(env.tryVersions(assetID)) == 2
	})
	secondVersionElapsed := time.Since(secondVersionStart)
	t.Logf("imported the second %s version in %s", heavyFileDescription, secondVersionElapsed)

	versions = env.versions(assetID)
	if len(versions) != 2 {
		t.Fatalf("modified file has %d versions, want 2", len(versions))
	}
	if versions[0].Number != 2 {
		t.Fatalf("newest version number = %d, want 2", versions[0].Number)
	}
	for _, version := range versions {
		if version.Size != heavyFileSize {
			t.Fatalf("version %d size = %s, want %s", version.Number, humanBytes(version.Size), humanBytes(heavyFileSize))
		}
	}
	if versions[0].SHA256 == versions[1].SHA256 {
		t.Fatal("both versions have the same content hash")
	}
	if updatedEntry := env.entries(created.ID)["large.bin"]; updatedEntry.SHA256 != versions[0].SHA256 {
		t.Fatalf("the workspace entry hash %s does not match the imported version hash %s",
			updatedEntry.SHA256, versions[0].SHA256)
	}
	asset, err = env.api.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("read the re-versioned asset: %v", err)
	}
	if asset.CurrentVersion.Number != 2 || asset.CurrentVersion.Size != heavyFileSize {
		t.Fatalf("current version after the change = %+v", asset.CurrentVersion)
	}

	// Read small ranges of both versions back through the adapter: the start
	// of the file is unchanged, the middle band changed.
	newest, previous := versions[0], versions[1]
	if got := readVersionRange(t, env, newest, 0, heavyBandSize); !bytes.Equal(got, firstBand) {
		t.Fatal("version 2 lost the band written at its start")
	}
	if got := readVersionRange(t, env, previous, middleOffset, heavyBandSize); !bytes.Equal(got, initialMiddleBand) {
		t.Fatal("version 1 does not contain its middle band")
	}
	if got := readVersionRange(t, env, newest, middleOffset, heavyBandSize); !bytes.Equal(got, modifiedBand) {
		t.Fatal("version 2 does not contain the rewritten middle band")
	}
	if unchanged := readVersionRange(t, env, previous, 0, heavyBandSize); !bytes.Equal(unchanged, firstBand) {
		t.Fatal("version 1 start differs from the file it was imported from")
	}

	after, err := env.service.blobs.Capacity()
	if err != nil {
		t.Fatalf("check the free space after the import: %v", err)
	}
	var usedBytes int64
	if capacity.AvailableBytes >= after.AvailableBytes {
		usedBytes = int64(capacity.AvailableBytes - after.AvailableBytes)
	} else {
		usedBytes = -int64(after.AvailableBytes - capacity.AvailableBytes)
	}
	blobBytes := testDirectorySize(t, filepath.Join(env.service.dataDir, "blobs"))
	t.Logf("disk: %s free before, %s free after (used delta %s); blob store holds %s",
		humanBytes(int64(capacity.AvailableBytes)), humanBytes(int64(after.AvailableBytes)),
		humanBytes(usedBytes), humanBytes(blobBytes))
	t.Logf("total test time: first version %s + second version %s",
		firstVersionElapsed, secondVersionElapsed)

	if err := env.close(); err != nil {
		t.Fatalf("close the desktop service: %v", err)
	}
}

// heavyBand makes a deterministic, non-compressible 4 KiB band.
func heavyBand(seed int64) []byte {
	random := rand.New(rand.NewSource(seed))
	band := make([]byte, heavyBandSize)
	for index := range band {
		band[index] = byte(random.Intn(256))
	}
	return band
}

// createHeavyFile writes a sparse file with two non-zero bands, so its chunks
// survive content-addressed deduplication in a meaningful way.
func createHeavyFile(t *testing.T, path string, size int64, firstBand, middleBand []byte, middleOffset int64) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create the sparse file: %v", err)
	}
	closeWithError := func() {
		if err := file.Close(); err != nil {
			t.Fatalf("close the sparse file: %v", err)
		}
	}
	if err := file.Truncate(size); err != nil {
		file.Close()
		t.Fatalf("truncate the sparse file: %v", err)
	}
	if _, err := file.WriteAt(firstBand, 0); err != nil {
		file.Close()
		t.Fatalf("write the first band: %v", err)
	}
	if _, err := file.WriteAt(middleBand, middleOffset); err != nil {
		file.Close()
		t.Fatalf("write the middle band: %v", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		t.Fatalf("sync the sparse file: %v", err)
	}
	closeWithError()
}

// modifyHeavyBand rewrites one band of the sparse file and touches it.
func modifyHeavyBand(t *testing.T, path string, offset int64, band []byte) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatalf("open the sparse file for the change: %v", err)
	}
	_, writeErr := file.WriteAt(band, offset)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("rewrite the middle band: %v %v", writeErr, closeErr)
	}
	// Make the change visible to the watcher even on filesystems with coarse
	// modification times.
	touched := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, touched, touched); err != nil {
		t.Fatalf("touch the changed sparse file: %v", err)
	}
}

// readVersionRange reads length bytes at offset from one version through the
// adapter, without loading the whole file.
func readVersionRange(t *testing.T, env *workspaceTestEnv, version localstore.Version, offset, length int64) []byte {
	t.Helper()
	reader, err := env.api.OpenOriginal(env.ctx, version)
	if err != nil {
		t.Fatalf("open version %s: %v", version.ID, err)
	}
	defer reader.Close()
	if _, err := reader.Seek(offset, io.SeekStart); err != nil {
		t.Fatalf("seek in version %s: %v", version.ID, err)
	}
	content := make([]byte, length)
	if _, err := io.ReadFull(reader, content); err != nil {
		t.Fatalf("read %d bytes at %d from version %s: %v", length, offset, version.ID, err)
	}
	return content
}

// testDirectorySize sums the regular file sizes under root.
func testDirectorySize(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		t.Fatalf("measure %s: %v", root, err)
	}
	return total
}
