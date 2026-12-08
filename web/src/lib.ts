import type { Asset, Filters, Metadata } from './types';

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** index;
  return `${value.toFixed(index > 0 && value < 10 ? 1 : 0).replace(/\.0$/, '')} ${units[index]}`;
}

export function formatDate(value: string): string {
  return new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }).format(new Date(value));
}

export function extension(filename: string): string {
  const parts = filename.split('.');
  return parts.length > 1 ? parts.at(-1)!.slice(0, 8).toUpperCase() : 'FILE';
}

export function metadataOf(asset: Asset): Metadata {
  return { title: asset.title, description: asset.description, tags: asset.tags, fields: asset.fields, favorite: asset.favorite };
}

export function filterQuery(filters: Filters, offset = 0): string {
  const parameters = new URLSearchParams({ limit: '60', offset: String(offset), sort: filters.sort });
  for (const name of ['query', 'kind', 'tag', 'collection'] as const) {
    if (filters[name]) parameters.set(name === 'query' ? 'q' : name, filters[name]);
  }
  if (filters.section === 'favorites') parameters.set('favorite', 'true');
  if (filters.section === 'shared') parameters.set('shared', 'true');
  if (filters.section === 'trash') parameters.set('trash', 'true');
  for (const [key, value] of Object.entries(filters.fields).sort(([left], [right]) => left.localeCompare(right))) {
    parameters.set(`field.${key}`, value);
  }
  if (filters.after) parameters.set('after', new Date(`${filters.after}T00:00:00Z`).toISOString());
  if (filters.before) {
    const end = new Date(`${filters.before}T00:00:00Z`);
    end.setUTCDate(end.getUTCDate() + 1);
    parameters.set('before', end.toISOString());
  }
  return parameters.toString();
}

let assetBase = '';

// The desktop shell serves originals and thumbnails from a loopback server
// with a random token. Server builds leave this empty and keep relative URLs.
export function setAssetBase(base: string): void {
  assetBase = base.replace(/\/+$/, '');
}

export function assetURL(path: string): string {
  return assetBase ? `${assetBase}${path}` : path;
}

export function thumbnailURL(asset: Asset): string {
  return assetURL(`/api/assets/${asset.id}/thumbnail?version=${asset.current_version.id}`);
}

export function fileURL(asset: Asset, download = false): string {
  return assetURL(`/api/assets/${asset.id}/file?version=${asset.current_version.id}${download ? '&download=1' : ''}`);
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'The request could not be completed';
}