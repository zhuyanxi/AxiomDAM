package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

func TestRelationDirectionsCyclesAndLifecycle(t *testing.T) {
	storage := testStore(t)
	assets := []Asset{}
	for _, digest := range []string{"a", "b", "c"} {
		asset, _, err := storage.Ingest(t.Context(), sampleInput(digest))
		if err != nil {
			t.Fatal(err)
		}
		assets = append(assets, asset)
	}
	first, second, third := assets[0].ID, assets[1].ID, assets[2].ID
	derived, err := storage.CreateRelation(t.Context(), first, second, "derived_from")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.CreateRelation(t.Context(), second, third, "derived_from"); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.CreateRelation(t.Context(), third, first, "derived_from"); !errors.Is(err, ErrRelationCycle) {
		t.Fatalf("cycle allowed: %v", err)
	}
	if _, err := storage.CreateRelation(t.Context(), first, first, "used_in"); !errors.Is(err, ErrInvalidRelation) {
		t.Fatal("self reference allowed")
	}
	if _, err := storage.CreateRelation(t.Context(), first, second, "derived_from"); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate relation allowed")
	}
	if _, err := storage.CreateRelation(t.Context(), first, third, "used_in"); err != nil {
		t.Fatal(err)
	}
	relations, err := storage.Relations(t.Context(), second)
	if err != nil || len(relations) != 2 {
		t.Fatalf("incoming/outgoing missing: %+v %v", relations, err)
	}
	if err := storage.RemoveRelation(t.Context(), third, derived.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("unrelated endpoint removed relation")
	}
	var export bytes.Buffer
	if err := storage.Export(t.Context(), &export); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&export)
	edges := 0
	for {
		var record struct {
			Relations []Relation `json:"relations"`
		}
		if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		edges += len(record.Relations)
	}
	if edges != 3 {
		t.Fatalf("export lost relations: %d", edges)
	}
	if err := storage.Trash(t.Context(), third); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.CreateRelation(t.Context(), second, third, "used_in"); !errors.Is(err, ErrNotFound) {
		t.Fatal("relation to trash allowed")
	}
	relations, err = storage.Relations(t.Context(), third)
	if err != nil || len(relations) != 2 || !relations[0].TargetDeleted {
		t.Fatalf("trash lost relation history: %+v %v", relations, err)
	}
	if _, err := storage.Restore(t.Context(), third); err != nil {
		t.Fatal(err)
	}
	if err := storage.Trash(t.Context(), third); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.pool.Exec(t.Context(), "UPDATE assets SET deleted_at=now()-interval '60 days' WHERE id=$1", third); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	cleanup, err := storage.PrepareCleanup(t.Context(), &cutoff)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close()
	if cleanup.Relations != 2 {
		t.Fatalf("cleanup did not report removed edges: %d", cleanup.Relations)
	}
	if err := cleanup.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	relations, err = storage.Relations(t.Context(), first)
	if err != nil || len(relations) != 1 || relations[0].ID != derived.ID {
		t.Fatalf("purge damaged retained edges: %+v %v", relations, err)
	}
	if err := storage.RemoveRelation(t.Context(), second, derived.ID); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentDerivedEdgesCannotFormCycle(t *testing.T) {
	storage := testStore(t)
	first, _, err := storage.Ingest(t.Context(), sampleInput("d"))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := storage.Ingest(t.Context(), sampleInput("e"))
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for _, direction := range [][2]string{{first.ID, second.ID}, {second.ID, first.ID}} {
		workers.Go(func() {
			_, err := storage.CreateRelation(t.Context(), direction[0], direction[1], "derived_from")
			results <- err
		})
	}
	workers.Wait()
	close(results)
	created, blocked := 0, 0
	for err := range results {
		if err == nil {
			created++
		} else if errors.Is(err, ErrRelationCycle) {
			blocked++
		} else {
			t.Fatal(err)
		}
	}
	if created != 1 || blocked != 1 {
		t.Fatalf("concurrent cycle protection failed: %d created, %d blocked", created, blocked)
	}
}
