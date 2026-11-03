CREATE TABLE metadata (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE assets (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 240),
    description TEXT NOT NULL DEFAULT '',
    tags TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
    fields TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(fields)),
    favorite INTEGER NOT NULL DEFAULT 0 CHECK (favorite IN (0, 1)),
    current_version_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT
);

CREATE TABLE versions (
    id TEXT PRIMARY KEY,
    asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    number INTEGER NOT NULL CHECK (number > 0),
    blob_ref TEXT NOT NULL,
    sha256 TEXT NOT NULL UNIQUE CHECK (length(sha256) = 64),
    filename TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    kind TEXT NOT NULL,
    size INTEGER NOT NULL CHECK (size >= 0),
    thumbnail_ref TEXT NOT NULL DEFAULT '',
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    UNIQUE (asset_id, number),
    UNIQUE (asset_id, id)
);

CREATE TABLE collections (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
    created_at TEXT NOT NULL
);

CREATE TABLE asset_collections (
    asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    PRIMARY KEY (asset_id, collection_id)
);

CREATE TABLE shares (
    id TEXT PRIMARY KEY,
    asset_id TEXT NOT NULL REFERENCES assets(id),
    version_id TEXT NOT NULL,
    token_hash BLOB NOT NULL UNIQUE,
    title TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    FOREIGN KEY (asset_id, version_id) REFERENCES versions(asset_id, id)
);

CREATE TABLE asset_relations (
    id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    target_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('derived_from', 'used_in')),
    created_at TEXT NOT NULL,
    CHECK (source_id <> target_id),
    UNIQUE (source_id, target_id, kind)
);

CREATE INDEX assets_recent ON assets(created_at DESC, id) WHERE deleted_at IS NULL;
CREATE INDEX assets_trash ON assets(deleted_at DESC) WHERE deleted_at IS NOT NULL;
CREATE INDEX versions_asset ON versions(asset_id, number DESC);
CREATE INDEX collections_assets ON asset_collections(collection_id, asset_id);
CREATE INDEX shares_asset ON shares(asset_id, created_at DESC);
CREATE INDEX asset_relations_incoming ON asset_relations(target_id, kind, source_id);