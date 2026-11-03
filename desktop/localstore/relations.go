package localstore

import (
	"context"
	"time"
)

const relationSelect = `SELECT r.id, r.source_id, r.target_id, r.kind,
	source.title, target.title, source.deleted_at IS NOT NULL, target.deleted_at IS NOT NULL, r.created_at
	FROM asset_relations r JOIN assets source ON source.id=r.source_id
	JOIN assets target ON target.id=r.target_id`

func scanRelation(row interface{ Scan(...any) error }) (Relation, error) {
	var relation Relation
	var sourceDeleted, targetDeleted int
	var created string
	err := row.Scan(&relation.ID, &relation.SourceID, &relation.TargetID, &relation.Kind,
		&relation.SourceTitle, &relation.TargetTitle, &sourceDeleted, &targetDeleted, &created)
	if err != nil {
		return Relation{}, databaseError(err)
	}
	relation.SourceDeleted = sourceDeleted != 0
	relation.TargetDeleted = targetDeleted != 0
	relation.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return relation, err
}

func (store *Store) Relations(ctx context.Context, assetID string) ([]Relation, error) {
	if _, err := store.Get(ctx, assetID); err != nil {
		return nil, err
	}
	rows, err := store.db.QueryContext(ctx, relationSelect+" WHERE r.source_id=? OR r.target_id=? ORDER BY r.created_at DESC, r.id", assetID, assetID)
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

func (store *Store) CreateRelation(ctx context.Context, sourceID, targetID, kind string) (Relation, error) {
	if sourceID == targetID || (kind != "derived_from" && kind != "used_in") {
		return Relation{}, ErrInvalidRelation
	}
	store.writes.Lock()
	defer store.writes.Unlock()
	transaction, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Relation{}, err
	}
	defer transaction.Rollback()
	var active int
	if err := transaction.QueryRowContext(ctx, `SELECT COUNT(*) FROM assets
		WHERE id IN (?, ?) AND deleted_at IS NULL`, sourceID, targetID).Scan(&active); err != nil {
		return Relation{}, err
	}
	if active != 2 {
		return Relation{}, ErrNotFound
	}
	if kind == "derived_from" {
		var cyclic bool
		err := transaction.QueryRowContext(ctx, `WITH RECURSIVE descendants(id) AS (
			SELECT ? UNION SELECT r.target_id FROM asset_relations r
			JOIN descendants d ON d.id=r.source_id WHERE r.kind='derived_from'
		) SELECT EXISTS(SELECT 1 FROM descendants WHERE id=?)`, targetID, sourceID).Scan(&cyclic)
		if err != nil {
			return Relation{}, err
		}
		if cyclic {
			return Relation{}, ErrRelationCycle
		}
	}
	id, err := newID()
	if err != nil {
		return Relation{}, err
	}
	if _, err := transaction.ExecContext(ctx, `INSERT INTO asset_relations(id, source_id, target_id, kind, created_at)
		VALUES(?, ?, ?, ?, ?)`, id, sourceID, targetID, kind, timestamp(time.Now())); err != nil {
		return Relation{}, databaseError(err)
	}
	relation, err := scanRelation(transaction.QueryRowContext(ctx, relationSelect+" WHERE r.id=?", id))
	if err != nil {
		return Relation{}, err
	}
	return relation, transaction.Commit()
}

func (store *Store) RemoveRelation(ctx context.Context, assetID, relationID string) error {
	store.writes.Lock()
	defer store.writes.Unlock()
	result, err := store.db.ExecContext(ctx, "DELETE FROM asset_relations WHERE id=? AND (source_id=? OR target_id=?)", relationID, assetID, assetID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	return nil
}
