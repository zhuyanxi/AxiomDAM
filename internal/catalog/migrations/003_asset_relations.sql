CREATE TABLE asset_relations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id uuid NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    target_id uuid NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('derived_from', 'used_in')),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (source_id <> target_id),
    UNIQUE (source_id, target_id, kind)
);

CREATE INDEX asset_relations_incoming ON asset_relations(target_id, kind, source_id);