package localstore

import (
	"context"
	"encoding/json"
	"io"
)

func (store *Store) Export(ctx context.Context, destination io.Writer) error {
	encoder := json.NewEncoder(destination)
	library, err := store.Library(ctx)
	if err != nil {
		return err
	}
	if err := encoder.Encode(map[string]any{"format": "axiomdam.metadata.v1", "collections": library.Collections}); err != nil {
		return err
	}
	rows, err := store.db.QueryContext(ctx, "SELECT id FROM assets ORDER BY id")
	if err != nil {
		return err
	}
	assetIDs := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		assetIDs = append(assetIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range assetIDs {
		asset, err := store.Get(ctx, id)
		if err != nil {
			return err
		}
		versions, err := store.Versions(ctx, id)
		if err != nil {
			return err
		}
		relations, err := store.outgoingRelations(ctx, id)
		if err != nil {
			return err
		}
		collectionIDs := []string{}
		for _, collection := range asset.Collections {
			collectionIDs = append(collectionIDs, collection.ID)
		}
		if err := encoder.Encode(map[string]any{
			"asset": asset, "versions": versions, "collection_ids": collectionIDs, "relations": relations,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (store *Store) outgoingRelations(ctx context.Context, assetID string) ([]Relation, error) {
	rows, err := store.db.QueryContext(ctx, relationSelect+" WHERE r.source_id=? ORDER BY r.id", assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Relation{}
	for rows.Next() {
		relation, err := scanRelation(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, relation)
	}
	return result, rows.Err()
}
