export type Kind = 'image' | 'video' | 'audio' | 'document' | 'design' | 'archive' | 'other';

export interface Version {
  id: string;
  number: number;
  blob_ref: string;
  sha256: string;
  filename: string;
  mime_type: string;
  kind: Kind;
  size: number;
  has_thumbnail: boolean;
  width: number;
  height: number;
  created_at: string;
}

export interface Collection {
  id: string;
  name: string;
  count: number;
}

export type RelationKind = 'derived_from' | 'used_in';

export interface AssetRelation {
  id: string;
  source_id: string;
  target_id: string;
  kind: RelationKind;
  source_title: string;
  target_title: string;
  source_deleted: boolean;
  target_deleted: boolean;
  created_at: string;
}

export interface Asset {
  id: string;
  title: string;
  description: string;
  tags: string[];
  fields: Record<string, string>;
  favorite: boolean;
  current_version: Version;
  collections: Collection[];
  created_at: string;
  updated_at: string;
  deleted_at: string | null;
}

export interface Metadata {
  title: string;
  description: string;
  tags: string[];
  fields: Record<string, string>;
  favorite: boolean;
}

export interface Library {
  asset_count: number;
  version_count: number;
  favorite_count: number;
  trash_count: number;
  shared_count: number;
  original_bytes: number;
  kinds: Partial<Record<Kind, number>>;
  tags: { name: string; count: number }[];
  field_facets: FieldFacet[];
  collections: Collection[];
  storage?: StorageCapacity;
}

export interface FieldFacet {
  key: string;
  values: { value: string; count: number }[];
}

export interface StorageCapacity {
  total_bytes: number;
  available_bytes: number;
  used_percent: number;
  available_inodes: number;
  state: 'ok' | 'warning' | 'critical';
}

export interface AssetPage {
  items: Asset[];
  total: number;
  limit: number;
  offset: number;
}

export interface Share {
  id: string;
  version_id: string;
  version_number: number;
  created_at: string;
  expires_at: string;
  revoked_at: string | null;
}

export interface PublicShare {
  title: string;
  version: Version;
  expires_at: string;
}

export interface Session {
  authenticated: boolean;
  max_upload_bytes: number;
  version: string;
  library_id: string;
}

export interface UploadResult {
  asset: Asset;
  duplicate: boolean;
}

export type Section = 'all' | 'favorites' | 'shared' | 'trash';

export interface Filters {
  section: Section;
  query: string;
  kind: string;
  tag: string;
  fields: Record<string, string>;
  collection: string;
  sort: string;
  after: string;
  before: string;
}