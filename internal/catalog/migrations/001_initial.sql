CREATE TABLE assets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 240),
    description text NOT NULL DEFAULT '',
    tags text[] NOT NULL DEFAULT '{}',
    fields jsonb NOT NULL DEFAULT '{}',
    favorite boolean NOT NULL DEFAULT false,
    current_version_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    search_document tsvector GENERATED ALWAYS AS (
        to_tsvector('simple', title || ' ' || description)
    ) STORED
);

CREATE TABLE versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id uuid NOT NULL REFERENCES assets(id),
    number integer NOT NULL CHECK (number > 0),
    blob_ref text NOT NULL,
    sha256 text NOT NULL UNIQUE CHECK (length(sha256) = 64),
    filename text NOT NULL,
    mime_type text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'document', 'archive', 'design', 'other')),
    size bigint NOT NULL CHECK (size >= 0),
    thumbnail_ref text NOT NULL DEFAULT '',
    width integer NOT NULL DEFAULT 0,
    height integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (asset_id, number),
    UNIQUE (asset_id, id)
);

ALTER TABLE assets ADD CONSTRAINT current_version_belongs_to_asset
    FOREIGN KEY (id, current_version_id) REFERENCES versions(asset_id, id)
    DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE collections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE asset_collections (
    asset_id uuid NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    collection_id uuid NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    PRIMARY KEY (asset_id, collection_id)
);

CREATE TABLE shares (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id uuid NOT NULL REFERENCES assets(id),
    version_id uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    title text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    FOREIGN KEY (asset_id, version_id) REFERENCES versions(asset_id, id)
);

CREATE INDEX assets_search ON assets USING gin(search_document);
CREATE INDEX assets_tags ON assets USING gin(tags);
CREATE INDEX assets_fields ON assets USING gin(fields);
CREATE INDEX assets_recent ON assets(created_at DESC, id) WHERE deleted_at IS NULL;
CREATE INDEX assets_trash ON assets(deleted_at DESC) WHERE deleted_at IS NOT NULL;
CREATE INDEX versions_asset ON versions(asset_id, number DESC);
CREATE INDEX collections_assets ON asset_collections(collection_id, asset_id);
CREATE INDEX shares_asset ON shares(asset_id, created_at DESC);