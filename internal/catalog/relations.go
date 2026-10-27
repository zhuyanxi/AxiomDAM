package catalog

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalidRelation = errors.New("relations require two different assets and a supported type")
	ErrRelationCycle   = errors.New("derived_from relations cannot form a cycle")
)

type Relation struct {
	ID            string    `json:"id"`
	SourceID      string    `json:"source_id"`
	TargetID      string    `json:"target_id"`
	Kind          string    `json:"kind"`
	SourceTitle   string    `json:"source_title"`
	TargetTitle   string    `json:"target_title"`
	SourceDeleted bool      `json:"source_deleted"`
	TargetDeleted bool      `json:"target_deleted"`
	CreatedAt     time.Time `json:"created_at"`
}

const relationSelect = `SELECT r.id::text, r.source_id::text, r.target_id::text, r.kind,
    source.title, target.title, source.deleted_at IS NOT NULL, target.deleted_at IS NOT NULL, r.created_at
    FROM asset_relations r JOIN assets source ON source.id=r.source_id JOIN assets target ON target.id=r.target_id`

func scanRelation(row rowScanner) (Relation, error) {
	var relation Relation
	err := row.Scan(&relation.ID, &relation.SourceID, &relation.TargetID, &relation.Kind,
		&relation.SourceTitle, &relation.TargetTitle, &relation.SourceDeleted, &relation.TargetDeleted, &relation.CreatedAt)
	return relation, databaseError(err)
}

func (storage *Store) Relations(ctx context.Context, assetID string) ([]Relation, error) {
	if _, err := storage.Get(ctx, assetID); err != nil {
		return nil, err
	}
	rows, err := storage.pool.Query(ctx, relationSelect+" WHERE r.source_id=$1 OR r.target_id=$1 ORDER BY r.created_at DESC, r.id", assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	relations := []Relation{}
	for rows.Next() {
		relation, err := scanRelation(rows)
		if err != nil {
			return nil, err
		}
		relations = append(relations, relation)
	}
	return relations, rows.Err()
}

func (storage *Store) CreateRelation(ctx context.Context, sourceID, targetID, kind string) (Relation, error) {
	if sourceID == targetID || (kind != "derived_from" && kind != "used_in") {
		return Relation{}, ErrInvalidRelation
	}
	transaction, err := storage.pool.Begin(ctx)
	if err != nil {
		return Relation{}, err
	}
	defer transaction.Rollback(ctx)
	if _, err := transaction.Exec(ctx, "LOCK TABLE asset_relations IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return Relation{}, err
	}
	rows, err := transaction.Query(ctx, "SELECT id::text FROM assets WHERE id IN ($1,$2) AND deleted_at IS NULL ORDER BY id FOR UPDATE", sourceID, targetID)
	if err != nil {
		return Relation{}, err
	}
	count := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return Relation{}, err
		}
		count++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Relation{}, err
	}
	if count != 2 {
		return Relation{}, ErrNotFound
	}
	if kind == "derived_from" {
		var cyclic bool
		err := transaction.QueryRow(ctx, `WITH RECURSIVE ancestors(id) AS (
            SELECT $2::uuid UNION
            SELECT r.target_id FROM asset_relations r JOIN ancestors a ON a.id=r.source_id WHERE r.kind='derived_from'
        ) SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=$1::uuid)`, sourceID, targetID).Scan(&cyclic)
		if err != nil {
			return Relation{}, err
		}
		if cyclic {
			return Relation{}, ErrRelationCycle
		}
	}
	var id string
	err = transaction.QueryRow(ctx, `INSERT INTO asset_relations(source_id,target_id,kind)
        VALUES($1,$2,$3) RETURNING id::text`, sourceID, targetID, kind).Scan(&id)
	if err != nil {
		return Relation{}, databaseError(err)
	}
	relation, err := scanRelation(transaction.QueryRow(ctx, relationSelect+" WHERE r.id=$1", id))
	if err != nil {
		return Relation{}, err
	}
	return relation, transaction.Commit(ctx)
}

func (storage *Store) RemoveRelation(ctx context.Context, assetID, relationID string) error {
	result, err := storage.pool.Exec(ctx, "DELETE FROM asset_relations WHERE id=$1 AND (source_id=$2 OR target_id=$2)", relationID, assetID)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
