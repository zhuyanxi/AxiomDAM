import { useDeferredValue, useEffect, useState } from 'react';
import { ArrowUpRight, GitBranch, Link, Plus, Search, Unlink } from 'lucide-react';
import { api } from './api';
import { errorMessage } from './lib';
import type { Asset, AssetPage, AssetRelation, RelationKind } from './types';
import { IconButton } from './ui';

export function RelationsPanel({ asset, onOpen, onChanged, notify }: {
  asset: Asset; onOpen: (asset: Asset) => void; onChanged: () => void; notify: (message: string) => void;
}) {
  const [relations, setRelations] = useState<AssetRelation[]>([]);
  const [candidates, setCandidates] = useState<Asset[]>([]);
  const [query, setQuery] = useState('');
  const deferredQuery = useDeferredValue(query);
  const [kind, setKind] = useState<RelationKind>('derived_from');
  const [targetID, setTargetID] = useState('');
  const [loading, setLoading] = useState(true);
  const [searching, setSearching] = useState(true);
  const [error, setError] = useState('');
  const [searchError, setSearchError] = useState('');
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const resource = `/api/assets/${asset.id}/relations`;

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    api<AssetRelation[]>(resource, { signal: controller.signal }).then(setRelations)
      .catch((failure: unknown) => { if (!controller.signal.aborted) setError(errorMessage(failure)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [resource, revision, asset.updated_at]);

  useEffect(() => {
    const controller = new AbortController();
    setSearching(true);
    setSearchError('');
    const parameters = new URLSearchParams({ q: deferredQuery, limit: '20', sort: 'name' });
    api<AssetPage>(`/api/assets?${parameters}`, { signal: controller.signal }).then((page) => {
      const items = page.items.filter((candidate) => candidate.id !== asset.id);
      setCandidates(items);
      setTargetID((previous) => items.some((candidate) => candidate.id === previous) ? previous : '');
    }).catch((failure: unknown) => { if (!controller.signal.aborted) setSearchError(errorMessage(failure)); })
      .finally(() => { if (!controller.signal.aborted) setSearching(false); });
    return () => controller.abort();
  }, [asset.id, deferredQuery]);

  async function execute(operation: () => Promise<void>) {
    setBusy(true);
    setError('');
    try { await operation(); } catch (failure) { setError(errorMessage(failure)); }
    finally { setBusy(false); }
  }

  return <div className="relations-panel">
    {!asset.deleted_at && <form className="relation-form" onSubmit={(event) => {
      event.preventDefault();
      void execute(async () => {
        await api<AssetRelation>(resource, { method: 'POST', body: JSON.stringify({ target_id: targetID, kind }) });
        setTargetID('');
        setRevision((previous) => previous + 1);
        onChanged();
        notify('Relationship added');
      });
    }}><h4>Add relationship</h4><label>Relationship<select aria-label="Relationship" value={kind} disabled={busy} onChange={(event) => setKind(event.target.value as RelationKind)}><option value="derived_from">Derived from</option><option value="used_in">Used in</option></select></label>
      <label>Find asset<div className="input-action"><Search size={15} /><input type="search" aria-label="Search assets to relate" placeholder="Title or filename" maxLength={200} value={query} disabled={busy} onChange={(event) => { setQuery(event.target.value); setTargetID(''); }} /></div></label>
      <label>Target asset<select required aria-label="Target asset" value={targetID} disabled={busy || searching} onChange={(event) => setTargetID(event.target.value)}><option value="">{searching ? 'Searching...' : candidates.length ? 'Select an asset' : 'No matching assets'}</option>{candidates.map((candidate) => <option value={candidate.id} key={candidate.id}>{candidate.title}</option>)}</select></label>
      {searchError && <p className="inline-error" role="alert">{searchError}</p>}
      <button className="button primary" type="submit" disabled={busy || searching || !targetID}><Plus size={16} />Add relationship</button>
    </form>}
    {error && <p className="inline-error" role="alert">{error}<button className="text-button" onClick={() => setRevision((previous) => previous + 1)}>Retry</button></p>}
    <div className="section-heading"><h4>Relationships</h4><span className="subtle-label">{relations.length}</span></div>
    {loading ? <p className="empty-inline muted" role="status">Loading relationships...</p> : relations.length === 0 ? <p className="empty-inline muted">No relationships</p> : <ul className="relation-list">{relations.map((relation) => {
      const outgoing = relation.source_id === asset.id;
      const relatedID = outgoing ? relation.target_id : relation.source_id;
      const title = outgoing ? relation.target_title : relation.source_title;
      const deleted = outgoing ? relation.target_deleted : relation.source_deleted;
      const label = relation.kind === 'derived_from' ? (outgoing ? 'Derived from' : 'Source for') : (outgoing ? 'Used in' : 'Uses');
      return <li key={relation.id}><div className="relation-symbol">{relation.kind === 'derived_from' ? <GitBranch size={18} /> : <Link size={18} />}</div><div className="relation-description"><span>{label}{deleted ? ' / In trash' : ''}</span><button className="relation-open" title={title} aria-label={`Open related asset ${title}`} disabled={busy} onClick={() => void execute(async () => onOpen(await api<Asset>(`/api/assets/${relatedID}`)))}>{title}<ArrowUpRight size={14} /></button></div><IconButton title={`Remove relationship with ${title}`} disabled={busy || Boolean(asset.deleted_at)} onClick={() => void execute(async () => {
        await api(`${resource}/${relation.id}`, { method: 'DELETE' });
        setRelations((previous) => previous.filter((item) => item.id !== relation.id));
        onChanged();
        notify('Relationship removed');
      })}><Unlink size={16} /></IconButton></li>;
    })}</ul>}
  </div>;
}