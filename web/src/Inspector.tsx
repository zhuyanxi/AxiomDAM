import { useEffect, useRef, useState } from 'react';
import { Check, Copy, Download, ExternalLink, Link, Plus, RotateCcw, Save, Star, Trash2, Upload, X } from 'lucide-react';
import { api, uploadAsset } from './api';
import { RelationsPanel } from './RelationsPanel';
import { assetURL, errorMessage, fileURL, formatBytes, formatDate, metadataOf, thumbnailURL } from './lib';
import type { Asset, Library, Metadata, Share, Version } from './types';
import { Confirm, IconButton, Modal, Preview } from './ui';

interface Field { id: string; key: string; value: string }

export function Inspector({ asset, library, maxBytes, onClose, onChanged, onOpen, notify }: {
  asset: Asset; library: Library; maxBytes: number; onClose: () => void; onChanged: (asset?: Asset) => void; onOpen: (asset: Asset) => void; notify: (message: string) => void;
}) {
  const [tab, setTab] = useState<'details' | 'versions' | 'relations' | 'sharing'>('details');
  const [draft, setDraft] = useState<Metadata>(metadataOf(asset));
  const [fields, setFields] = useState<Field[]>([]);
  const [collections, setCollections] = useState<string[]>([]);
  const [tag, setTag] = useState('');
  const [versions, setVersions] = useState<Version[]>([]);
  const [shares, setShares] = useState<Share[]>([]);
  const [expiry, setExpiry] = useState('168');
  const [shareURL, setShareURL] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [confirmTrash, setConfirmTrash] = useState(false);
  const [progress, setProgress] = useState<number | null>(null);
  const versionInput = useRef<HTMLInputElement>(null);
  const versionAbort = useRef<AbortController | null>(null);
  const resource = `/api/assets/${asset.id}`;
  const trashed = Boolean(asset.deleted_at);

  useEffect(() => {
    setDraft(metadataOf(asset));
    setFields(Object.entries(asset.fields).map(([key, value]) => ({ id: crypto.randomUUID(), key, value })));
    setCollections(asset.collections.map((collection) => collection.id));
    setTag('');
  }, [asset]);

  useEffect(() => {
    const controller = new AbortController();
    setError('');
    Promise.all([
      api<Version[]>(`${resource}/versions`, { signal: controller.signal }),
      api<Share[]>(`${resource}/shares`, { signal: controller.signal }),
    ]).then(([history, links]) => { setVersions(history); setShares(links); })
      .catch((failure: unknown) => { if (!controller.signal.aborted) setError(errorMessage(failure)); });
    return () => controller.abort();
  }, [resource, asset.updated_at]);

  useEffect(() => () => versionAbort.current?.abort(), []);

  async function action(operation: () => Promise<void>) {
    setBusy(true);
    setError('');
    try { await operation(); } catch (failure) { setError(errorMessage(failure)); }
    finally { setBusy(false); }
  }

  function addTag() {
    const value = tag.trim();
    if (!value || draft.tags.includes(value)) { setTag(''); return; }
    if (value.length > 64 || draft.tags.length >= 30) { setError('Use up to 30 tags, each at most 64 characters'); return; }
    setDraft({ ...draft, tags: [...draft.tags, value] });
    setTag('');
  }

  async function save() {
    const nextFields: Record<string, string> = {};
    for (const field of fields) {
      const key = field.key.trim();
      if (!key || Object.hasOwn(nextFields, key)) throw new Error('Custom field names must be nonempty and unique');
      Object.defineProperty(nextFields, key, { value: field.value, enumerable: true, configurable: true, writable: true });
    }
    const pendingTag = tag.trim();
    const metadata = { ...draft, fields: nextFields, tags: pendingTag && !draft.tags.includes(pendingTag) ? [...draft.tags, pendingTag] : draft.tags };
    let next = await api<Asset>(resource, { method: 'PATCH', body: JSON.stringify(metadata) });
    try {
      next = await api<Asset>(`${resource}/collections`, { method: 'PUT', body: JSON.stringify({ collection_ids: collections }) });
    } catch (failure) {
      onChanged(next);
      throw new Error(`Metadata saved, but collections could not be saved: ${errorMessage(failure)}`);
    }
    onChanged(next);
    notify('Changes saved');
  }

  async function newVersion(file: File) {
    if (file.size > maxBytes) { setError(`File exceeds ${formatBytes(maxBytes)}`); return; }
    const controller = new AbortController();
    versionAbort.current = controller;
    setProgress(0);
    await action(async () => {
      try {
        const result = await uploadAsset(file, { versionOf: asset.id, signal: controller.signal, onProgress: setProgress });
        onChanged(result.asset);
        notify(result.duplicate ? 'This content is already in the version history' : 'New version imported');
      } finally { setProgress(null); }
    });
  }

  async function copy(value: string) {
    try { await navigator.clipboard.writeText(value); notify('Copied to clipboard'); }
    catch { setError('Clipboard is unavailable. Select and copy the value directly'); }
  }

  const changed = JSON.stringify(draft) !== JSON.stringify(metadataOf(asset)) || tag.trim() !== '' ||
    JSON.stringify(fields.map(({ key, value }) => [key, value])) !== JSON.stringify(Object.entries(asset.fields)) ||
    [...collections].sort().join() !== asset.collections.map((collection) => collection.id).sort().join();

  return <>
    <Modal title="Asset details" onClose={onClose} className="drawer" dismissible={!busy}>
      <div className="drawer-scroll">
        <Preview version={asset.current_version} thumbnail={thumbnailURL(asset)} file={fileURL(asset)} />
        <div className="detail-heading"><div><span className="eyebrow">{asset.current_version.kind} / v{asset.current_version.number}</span><h3 title={asset.title}>{asset.title}</h3></div>
          <a className="icon-button" title="Download original" aria-label="Download original" href={fileURL(asset, true)}><Download size={19} /></a></div>
        {trashed && <div className="trash-banner"><Trash2 size={16} /><span>In trash</span><button className="text-button" disabled={busy} onClick={() => void action(async () => { onChanged(await api<Asset>(`${resource}/restore`, { method: 'POST' })); notify('Asset restored'); })}><RotateCcw size={15} />Restore</button></div>}
        <div className="detail-tabs" role="tablist" aria-label="Asset views">{(['details', 'versions', 'relations', 'sharing'] as const).map((name) => <button key={name} role="tab" aria-selected={tab === name} aria-controls={`panel-${name}`} id={`tab-${name}`} onClick={() => setTab(name)}>{name === 'details' ? 'Details' : name === 'versions' ? `Versions${versions.length ? ` (${versions.length})` : ''}` : name === 'relations' ? 'Relations' : 'Sharing'}</button>)}</div>
        {error && <div className="detail-error inline-error" role="alert">{error}</div>}
        <section className="detail-panel" role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`}>
          {tab === 'details' && <form id="metadata-form" onSubmit={(event) => { event.preventDefault(); void action(save); }}>
            <fieldset disabled={busy || trashed} className="metadata-fields">
              <label>Title<input value={draft.title} maxLength={240} required onChange={(event) => setDraft({ ...draft, title: event.target.value })} /></label>
              <label>Description<textarea value={draft.description} maxLength={10000} rows={3} placeholder="Add a description" onChange={(event) => setDraft({ ...draft, description: event.target.value })} /></label>
              <label className="checkbox-label"><input type="checkbox" checked={draft.favorite} onChange={(event) => setDraft({ ...draft, favorite: event.target.checked })} /><Star size={15} />Favorite</label>
              <div className="field-group"><label htmlFor="new-tag">Tags</label><div className="tag-editor">{draft.tags.map((value) => <span className="tag" key={value}>{value}<IconButton title={`Remove tag ${value}`} onClick={() => setDraft({ ...draft, tags: draft.tags.filter((item) => item !== value) })}><X size={12} /></IconButton></span>)}</div>
                <div className="input-action"><input id="new-tag" value={tag} maxLength={64} placeholder="Add a tag" onChange={(event) => setTag(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter' && !event.nativeEvent.isComposing) { event.preventDefault(); addTag(); } }} /><IconButton title="Add tag" onClick={addTag}><Plus size={18} /></IconButton></div></div>
              <div className="field-group"><div className="field-group-heading"><label>Custom fields</label><IconButton title="Add custom field" disabled={fields.length >= 30} onClick={() => setFields([...fields, { id: crypto.randomUUID(), key: '', value: '' }])}><Plus size={16} /></IconButton></div>
                {fields.map((field) => <div key={field.id} className="custom-field-row"><input aria-label="Field name" placeholder="Field name" maxLength={64} required value={field.key} onChange={(event) => setFields(fields.map((item) => item.id === field.id ? { ...item, key: event.target.value } : item))} /><input aria-label={`Value for ${field.key || 'field'}`} placeholder="Value" maxLength={1000} value={field.value} onChange={(event) => setFields(fields.map((item) => item.id === field.id ? { ...item, value: event.target.value } : item))} /><IconButton title={`Remove field ${field.key}`} onClick={() => setFields(fields.filter((item) => item.id !== field.id))}><X size={15} /></IconButton></div>)}
              </div>
              {library.collections.length > 0 && <div className="field-group"><label>Collections</label><div className="collection-checks">{library.collections.map((collection) => <label className="checkbox-label" key={collection.id}><input type="checkbox" checked={collections.includes(collection.id)} onChange={(event) => setCollections(event.target.checked ? [...collections, collection.id] : collections.filter((id) => id !== collection.id))} /><span>{collection.name}</span></label>)}</div></div>}
            </fieldset>
            <div className="file-information"><h4>File information</h4><dl>
              <dt>Filename</dt><dd>{asset.current_version.filename}</dd><dt>Format</dt><dd>{asset.current_version.mime_type}</dd><dt>Size</dt><dd>{formatBytes(asset.current_version.size)}</dd>
              {asset.current_version.width > 0 && <><dt>Dimensions</dt><dd>{asset.current_version.width} x {asset.current_version.height} px</dd></>}
              <dt>Imported</dt><dd>{formatDate(asset.created_at)}</dd><dt>Updated</dt><dd>{formatDate(asset.updated_at)}</dd>
            </dl><div className="checksum"><span>SHA-256</span><code title={asset.current_version.sha256}>{asset.current_version.sha256}</code><IconButton title="Copy checksum" onClick={() => void copy(asset.current_version.sha256)}><Copy size={14} /></IconButton></div></div>
          </form>}
          {tab === 'versions' && <>
            <div className="section-heading"><h4>Version history</h4><button className="button compact" disabled={busy || trashed} onClick={() => versionInput.current?.click()}><Upload size={15} />New version</button></div>
            <input type="file" className="visually-hidden" aria-label="Choose new version" ref={versionInput} disabled={busy || trashed} onChange={(event) => { const file = event.target.files?.[0]; if (file) void newVersion(file); event.target.value = ''; }} />
            {progress !== null && <div className="version-progress"><progress value={progress} max={100} aria-label="New version upload progress" /><span>{progress >= 99 ? 'Processing...' : `${progress}%`}</span><IconButton title="Cancel version upload" onClick={() => versionAbort.current?.abort()}><X size={16} /></IconButton></div>}
            <ol className="version-list">{versions.map((version) => <li key={version.id}><div className="version-number">{version.number}</div><div className="version-description"><strong title={version.filename}>{version.filename}</strong><span>{formatDate(version.created_at)} / {formatBytes(version.size)}</span>{version.id === asset.current_version.id && <span className="current-label"><Check size={11} />Current</span>}</div><div className="version-actions">
              <a className="icon-button" aria-label={`Download version ${version.number}`} title={`Download version ${version.number}`} href={assetURL(`${resource}/versions/${version.id}/file?download=1`)}><Download size={16} /></a>
              {version.id !== asset.current_version.id && <IconButton title={`Make version ${version.number} current`} disabled={busy || trashed} onClick={() => void action(async () => { onChanged(await api<Asset>(`${resource}/current-version`, { method: 'PUT', body: JSON.stringify({ version_id: version.id }) })); notify(`Version ${version.number} restored`); })}><RotateCcw size={16} /></IconButton>}
            </div></li>)}</ol>
          </>}
          {tab === 'relations' && <RelationsPanel asset={asset} onOpen={(next) => {
            if (changed) { setError('Save your changes before opening another asset'); return; }
            onOpen(next);
          }} onChanged={() => onChanged()} notify={notify} />}
          {tab === 'sharing' && <>
            <div className="section-heading"><h4>Create link</h4><span className="subtle-label">Version {asset.current_version.number}</span></div>
            {import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' && <p className="muted">This preview link only opens in this local AxiomDAM installation.</p>}
            <div className="share-create"><label>Expires in<select value={expiry} disabled={busy || trashed} onChange={(event) => setExpiry(event.target.value)}><option value="1">1 hour</option><option value="24">1 day</option><option value="168">7 days</option><option value="720">30 days</option></select></label><button className="button primary" disabled={busy || trashed} onClick={() => void action(async () => {
              const result = await api<{ share: Share; url: string }>(`${resource}/shares`, { method: 'POST', body: JSON.stringify({ expires_in_hours: Number(expiry) }) });
              setShareURL(result.url); setShares([result.share, ...shares]); onChanged();
            })}><Link size={16} />Create link</button></div>
            {shareURL && <div className="share-result"><label htmlFor="created-share-url">{import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' ? 'Local preview link' : 'Share link'}</label><div className="input-action"><input id="created-share-url" readOnly value={shareURL} onFocus={(event) => event.target.select()} /><IconButton title="Copy share link" onClick={() => void copy(shareURL)}><Copy size={17} /></IconButton><a className="icon-button" href={shareURL} target={import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' ? undefined : '_blank'} rel="noreferrer" title="Open share link" aria-label="Open share link"><ExternalLink size={17} /></a></div></div>}
            <h4 className="links-heading">Links</h4>{shares.length === 0 ? <p className="muted empty-inline">No shared links</p> : <ul className="share-list">{shares.map((share) => {
              const active = !share.revoked_at && new Date(share.expires_at).getTime() > Date.now();
              return <li key={share.id}><div className="share-link-icon"><Link size={18} /></div><div><strong>Version {share.version_number}</strong><span>{share.revoked_at ? 'Revoked' : active ? `Expires ${formatDate(share.expires_at)}` : 'Expired'}</span></div>{active && <button className="text-button destructive" disabled={busy} onClick={() => void action(async () => {
                await api(`${resource}/shares/${share.id}`, { method: 'DELETE' });
                setShares(shares.map((item) => item.id === share.id ? { ...item, revoked_at: new Date().toISOString() } : item)); onChanged(); notify('Share link revoked');
              })}>Revoke</button>}</li>;
            })}</ul>}
          </>}
        </section>
      </div>
      <footer className="drawer-footer">{!trashed && <IconButton title="Move asset to trash" disabled={busy} onClick={() => setConfirmTrash(true)}><Trash2 size={18} /></IconButton>}<span />
        {tab === 'details' && !trashed && <button type="submit" form="metadata-form" className="button primary" disabled={!changed || busy}><Save size={16} />{busy ? 'Saving...' : 'Save changes'}</button>}
        {trashed && <button className="button primary" disabled={busy} onClick={() => void action(async () => { onChanged(await api<Asset>(`${resource}/restore`, { method: 'POST' })); notify('Asset restored'); })}><RotateCcw size={16} />Restore asset</button>}
      </footer>
    </Modal>
    {confirmTrash && <Confirm title="Move asset to trash?" message="All shared links for this asset will be revoked. The original and version history will be retained." action="Move to trash" onClose={() => setConfirmTrash(false)} onConfirm={async () => { await api(resource, { method: 'DELETE' }); onChanged(); onClose(); notify('Asset moved to trash'); }} />}
  </>;
}