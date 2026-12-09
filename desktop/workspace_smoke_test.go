package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

// TestWorkspaceSmoke is the fast end-to-end check of the workspace feature on
// the real desktop service. It is meant for `make desktop-smoke`: it creates a
// workspace, indexes a file, imports a changed version, marks a deletion
// missing, removes the workspace and closes the service, without deep
// assertions on timing.
func TestWorkspaceSmoke(t *testing.T) {
	env := newWorkspaceTestEnv(t)
	ctx := env.ctx
	workspaceDirectory := t.TempDir()

	content := []byte("smoke: original\n")
	path := writeWorkspaceFile(t, workspaceDirectory, "note.txt", content)

	created, err := env.api.CreateWorkspace(ctx, "Smoke", workspaceDirectory)
	if err != nil {
		t.Fatalf("create the workspace: %v", err)
	}

	env.wait("the workspace file to be indexed", func() bool {
		entries := env.tryEntries(created.ID)
		return entries["note.txt"].SHA256 == sha256Hex(content) &&
			env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 1
	})
	assetID := env.entries(created.ID)["note.txt"].AssetID

	// An explicit rescan must not be needed for the change to be picked up,
	// but the API must accept the request.
	if err := env.api.ScanWorkspace(ctx, created.ID); err != nil {
		t.Fatalf("rescan the workspace: %v", err)
	}

	modified := []byte("smoke: changed version\n")
	writeWorkspaceFile(t, workspaceDirectory, "note.txt", modified)
	env.wait("the changed file to become version 2", func() bool {
		versions := env.tryVersions(assetID)
		return len(versions) == 2 && env.tryTotal(localstore.Filter{Collection: created.CollectionID}) == 1
	})
	versions := env.versions(assetID)
	if versions[0].Number != 2 {
		t.Fatalf("newest version number = %d, want 2", versions[0].Number)
	}
	asset, err := env.api.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("read the changed asset: %v", err)
	}
	if current := env.readVersion(asset.CurrentVersion); !bytes.Equal(current, modified) {
		t.Fatalf("current version content = %q, want %q", current, modified)
	}

	if err := removeFile(path); err != nil {
		t.Fatalf("remove the workspace file: %v", err)
	}
	env.wait("the removed file to be marked missing", func() bool {
		entry, ok := env.tryEntries(created.ID)["note.txt"]
		return ok && entry.Missing
	})
	if _, err := env.api.GetAsset(ctx, assetID); err != nil {
		t.Fatalf("the asset of the removed file left the library: %v", err)
	}

	// Removing the workspace forgets it and keeps its collection and assets.
	if err := env.api.RemoveWorkspace(ctx, created.ID); err != nil {
		t.Fatalf("remove the workspace: %v", err)
	}
	listed, err := env.api.ListWorkspaces(ctx)
	if err != nil {
		t.Fatalf("list the workspaces: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("the removed workspace is still listed: %+v", listed)
	}
	if total := env.tryTotal(localstore.Filter{Collection: created.CollectionID}); total == 0 {
		t.Fatal("removing the workspace removed its assets from the library")
	}

	// Opening the folder of an unknown workspace must fail without opening a
	// file manager window.
	if err := env.api.OpenWorkspaceFolder(ctx, "not-a-workspace"); err == nil {
		t.Fatal("opening the folder of an unknown workspace succeeded")
	} else if !isWorkspaceNotFound(err) {
		t.Fatalf("opening the folder of an unknown workspace returned %v", err)
	}

	start := time.Now()
	if err := env.close(); err != nil {
		t.Fatalf("close the desktop service: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("closing the service took %s", elapsed)
	}
}
