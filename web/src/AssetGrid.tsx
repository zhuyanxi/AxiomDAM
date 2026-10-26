import { Check, Download, Star } from 'lucide-react';
import { extension, fileURL, formatBytes, formatDate, thumbnailURL } from './lib';
import type { Asset } from './types';
import { IconButton, Visual } from './ui';

interface Props {
  assets: Asset[];
  mode: 'grid' | 'list';
  selected: Set<string>;
  onSelect: (asset: Asset) => void;
  onToggle: (id: string) => void;
  onToggleAll: () => void;
  onFavorite: (asset: Asset) => void;
}

export function AssetGrid({ assets, mode, selected, onSelect, onToggle, onToggleAll, onFavorite }: Props) {
  if (mode === 'list') return <div className="asset-table-scroll"><table className="asset-table">
    <thead><tr><th className="selection-column"><input type="checkbox" aria-label="Select all assets on this page" checked={assets.length > 0 && assets.every((asset) => selected.has(asset.id))} onChange={onToggleAll} /></th><th>Name</th><th>Format</th><th>Size</th><th>Imported</th><th><span className="visually-hidden">Actions</span></th></tr></thead>
    <tbody>{assets.map((asset) => <tr key={asset.id} className={selected.has(asset.id) ? 'selected-row' : ''}>
      <td><input type="checkbox" checked={selected.has(asset.id)} aria-label={`Select ${asset.title}`} onChange={() => onToggle(asset.id)} /></td>
      <td><button className="table-asset" onClick={() => onSelect(asset)}><Visual version={asset.current_version} source={thumbnailURL(asset)} /><span><strong>{asset.title}</strong><small>{asset.current_version.filename}</small></span></button></td>
      <td><span className="format-label">{extension(asset.current_version.filename)}</span></td><td className="mono">{formatBytes(asset.current_version.size)}</td><td>{formatDate(asset.created_at)}</td>
      <td><div className="row-actions"><IconButton title={`${asset.favorite ? 'Remove' : 'Add'} ${asset.title} ${asset.favorite ? 'from' : 'to'} favorites`} className={`icon-button ${asset.favorite ? 'is-favorite' : ''}`} disabled={Boolean(asset.deleted_at)} onClick={() => onFavorite(asset)}><Star size={16} fill={asset.favorite ? 'currentColor' : 'none'} /></IconButton><a className="icon-button" href={fileURL(asset, true)} title={`Download ${asset.title}`} aria-label={`Download ${asset.title}`}><Download size={16} /></a></div></td>
    </tr>)}</tbody>
  </table></div>;

  return <div className="asset-grid">{assets.map((asset) => <article key={asset.id} className={`asset-card ${selected.has(asset.id) ? 'is-selected' : ''}`}>
    <button className="asset-open" onClick={() => onSelect(asset)} aria-label={`Open ${asset.title}`}><Visual key={asset.current_version.id} version={asset.current_version} source={thumbnailURL(asset)} /><span className="asset-caption"><strong title={asset.title}>{asset.title}</strong><span><span>{extension(asset.current_version.filename)}</span><span>{formatBytes(asset.current_version.size)}</span>{asset.current_version.number > 1 && <span className="version-caption">v{asset.current_version.number}</span>}</span></span></button>
    <label className={`asset-checkbox ${selected.has(asset.id) ? 'checked' : ''}`} title={`Select ${asset.title}`}><input type="checkbox" checked={selected.has(asset.id)} aria-label={`Select ${asset.title}`} onChange={() => onToggle(asset.id)} />{selected.has(asset.id) && <Check size={13} />}</label>
    <IconButton title={`${asset.favorite ? 'Remove' : 'Add'} ${asset.title} ${asset.favorite ? 'from' : 'to'} favorites`} className={`icon-button asset-star ${asset.favorite ? 'is-favorite' : ''}`} disabled={Boolean(asset.deleted_at)} onClick={() => onFavorite(asset)}><Star size={16} fill={asset.favorite ? 'currentColor' : 'none'} /></IconButton>
    {asset.tags.length > 0 && <div className="asset-tags">{asset.tags.slice(0, 2).map((tag) => <span key={tag} title={tag}>{tag}</span>)}{asset.tags.length > 2 && <span>+{asset.tags.length - 2}</span>}</div>}
  </article>)}</div>;
}