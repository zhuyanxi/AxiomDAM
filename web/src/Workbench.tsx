import { useDeferredValue, useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { ArrowDownWideNarrow, ArrowLeft, ArrowRight, CalendarDays, Check, ChevronRight, CircleAlert, Cloud, CloudUpload, Download, Folder, FolderOpen, FolderPlus, Grid2X2, HardDrive, Images, Link, List, LogOut, Menu, Plus, RotateCcw, Search, Settings2, SlidersHorizontal, Star, Tag, Trash2, Upload, X } from 'lucide-react';
import { api } from './api';
import { AssetGrid } from './AssetGrid';
import { CloudSyncSettings } from './CloudSyncSettings';
import { LocalStorageSettings } from './LocalStorageSettings';
import { Inspector } from './Inspector';
import { assetURL, errorMessage, filterQuery, formatBytes, metadataOf } from './lib';
import type { Asset, AssetPage, Collection, Filters, Kind, Library, Section, Session, StorageCapacity } from './types';
import { Brand, Confirm, IconButton, Modal, TypeIcon } from './ui';
import { UploadDialog } from './UploadDialog';

const initialFilters: Filters = { section: 'all', query: '', kind: '', tag: '', fields: {}, collection: '', sort: 'newest', after: '', before: '' };
const emptyLibrary: Library = { asset_count: 0, version_count: 0, favorite_count: 0, trash_count: 0, shared_count: 0, original_bytes: 0, kinds: {}, tags: [], field_facets: [], collections: [] };
const kinds: { id: Kind; label: string }[] = [{ id: 'image', label: 'Images' }, { id: 'video', label: 'Videos' }, { id: 'audio', label: 'Audio' }, { id: 'design', label: 'Design files' }, { id: 'document', label: 'Documents' }, { id: 'archive', label: 'Archives' }, { id: 'other', label: 'Other' }];
type SettingsTab = 'metadata' | 'storage' | 'cloud';

export function Workbench({ session, onSignOut }: { session: Session; onSignOut: () => void }) {
  const [filters, setFilters] = useState(initialFilters);
  const deferredQuery = useDeferredValue(filters.query);
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<AssetPage>({ items: [], total: 0, offset: 0, limit: 60 });
  const [library, setLibrary] = useState<Library>(emptyLibrary);
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [libraryError, setLibraryError] = useState('');
  const [storageError, setStorageError] = useState('');
  const [mode, setMode] = useState<'grid' | 'list'>('grid');
  const [selected, setSelected] = useState<Asset | null>(null);
  const [selectedIDs, setSelectedIDs] = useState<Set<string>>(new Set());
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [dateOpen, setDateOpen] = useState(false);
  const [fieldsOpen, setFieldsOpen] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [uploadFiles, setUploadFiles] = useState<File[] | null>(null);
  const [newCollection, setNewCollection] = useState(false);
  const [collectionName, setCollectionName] = useState('');
  const [collectionError, setCollectionError] = useState('');
  const [collectionBusy, setCollectionBusy] = useState(false);
  const [deleteCollection, setDeleteCollection] = useState(false);
  const [bulkTrash, setBulkTrash] = useState(false);
  const [bulkCollection, setBulkCollection] = useState(false);
  const [collectionTarget, setCollectionTarget] = useState('');
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('metadata');
  const [toast, setToast] = useState<{ message: string; error: boolean } | null>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const query = filterQuery({ ...filters, query: deferredQuery }, offset);
  const settingsTabs: SettingsTab[] = import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' ? ['metadata', 'storage', 'cloud'] : ['metadata'];

  function handleSettingsTabKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const currentIndex = Math.max(0, settingsTabs.indexOf(settingsTab));
    let nextIndex: number;
    switch (event.key) {
      case 'ArrowDown':
      case 'ArrowRight':
        nextIndex = (currentIndex + 1) % settingsTabs.length;
        break;
      case 'ArrowUp':
      case 'ArrowLeft':
        nextIndex = (currentIndex - 1 + settingsTabs.length) % settingsTabs.length;
        break;
      case 'Home':
        nextIndex = 0;
        break;
      case 'End':
        nextIndex = settingsTabs.length - 1;
        break;
      default:
        return;
    }
    event.preventDefault();
    const nextTab = settingsTabs[nextIndex];
    if (!nextTab) return;
    setSettingsTab(nextTab);
    window.requestAnimationFrame(() => document.getElementById(`settings-tab-${nextTab}`)?.focus());
  }

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    api<AssetPage>(`/api/assets?${query}`, { signal: controller.signal }).then((result) => {
      setPage(result);
      if (result.total > 0 && offset >= result.total) setOffset(Math.floor((result.total - 1) / 60) * 60);
    }).catch((failure: unknown) => { if (!controller.signal.aborted) setError(errorMessage(failure)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [query, revision, offset]);

  useEffect(() => {
    const controller = new AbortController();
    setLibraryError('');
    api<Library>('/api/library', { signal: controller.signal }).then(setLibrary)
      .catch((failure: unknown) => { if (!controller.signal.aborted) setLibraryError(errorMessage(failure)); });
    return () => controller.abort();
  }, [revision]);

  useEffect(() => {
    const controller = new AbortController();
    const check = () => api<StorageCapacity>('/api/storage', { signal: controller.signal })
      .then((storage) => { setStorageError(''); setLibrary((previous) => ({ ...previous, storage })); })
      .catch((failure: unknown) => { if (!controller.signal.aborted) setStorageError(errorMessage(failure)); });
    const timer = window.setInterval(() => void check(), 60_000);
    return () => { window.clearInterval(timer); controller.abort(); };
  }, []);

  useEffect(() => {
    if (!toast) return;
    const timer = window.setTimeout(() => setToast(null), 4500);
    return () => window.clearTimeout(timer);
  }, [toast]);

  function notify(message: string, failure = false) { setToast({ message, error: failure }); }
  function refresh(asset?: Asset) {
    if (asset) setSelected((previous) => previous?.id === asset.id ? asset : previous);
    setRevision((previous) => previous + 1);
  }
  function change(next: Partial<Filters>) {
    setOffset(0);
    setSelectedIDs(new Set());
    setFilters((previous) => ({ ...previous, ...next }));
  }
  function navigate(section: Section, kind = '', collection = '') {
    change({ ...initialFilters, section, kind, collection });
    setSidebarOpen(false);
  }
  function addFieldFilter() {
    const facet = library.field_facets.find((field) => !Object.hasOwn(filters.fields, field.key) && field.values.length > 0);
    if (!facet) { notify('All available fields are already filtered', true); return; }
    change({ fields: { ...filters.fields, [facet.key]: facet.values[0].value } });
    setFieldsOpen(true);
  }
  function changeFieldKey(previousKey: string, nextKey: string) {
    const facet = library.field_facets.find((field) => field.key === nextKey);
    if (!facet || (nextKey !== previousKey && Object.hasOwn(filters.fields, nextKey))) return;
    const fields = { ...filters.fields };
    delete fields[previousKey];
    fields[nextKey] = facet.values[0]?.value ?? '';
    change({ fields });
  }
  async function run(operation: () => Promise<void>) {
    try { await operation(); } catch (failure) { notify(errorMessage(failure), true); }
  }
  async function favorite(asset: Asset) {
    await run(async () => {
      const next = await api<Asset>(`/api/assets/${asset.id}`, { method: 'PATCH', body: JSON.stringify({ ...metadataOf(asset), favorite: !asset.favorite }) });
      refresh(next);
    });
  }
  function toggle(id: string) {
    setSelectedIDs((previous) => { const next = new Set(previous); if (next.has(id)) next.delete(id); else next.add(id); return next; });
  }
  async function bulk(operation: 'trash' | 'restore' | 'collection') {
    const ids = [...selectedIDs];
    const results = await Promise.allSettled(ids.map((id) => {
      if (operation === 'collection') {
        const asset = page.items.find((item) => item.id === id)!;
        return api(`/api/assets/${id}/collections`, { method: 'PUT', body: JSON.stringify({ collection_ids: [...new Set([...asset.collections.map((collection) => collection.id), collectionTarget])] }) });
      }
      return api(`/api/assets/${id}${operation === 'restore' ? '/restore' : ''}`, { method: operation === 'restore' ? 'POST' : 'DELETE' });
    }));
    const failed = ids.filter((_, index) => results[index].status === 'rejected');
    setSelectedIDs(new Set(failed));
    refresh();
    if (failed.length) throw new Error(`${ids.length - failed.length} completed; ${failed.length} could not be updated`);
    notify(`${ids.length} asset${ids.length === 1 ? '' : 's'} ${operation === 'trash' ? 'moved to trash' : operation === 'restore' ? 'restored' : 'added to collection'}`);
  }

  const activeCollection = library.collections.find((collection) => collection.id === filters.collection);
  const title = activeCollection?.name ?? (filters.section === 'favorites' ? 'Favorites' : filters.section === 'shared' ? 'Shared assets' : filters.section === 'trash' ? 'Trash' : kinds.find((kind) => kind.id === filters.kind)?.label ?? 'All assets');
  const hasFilters = Boolean(filters.query || filters.tag || filters.after || filters.before || Object.keys(filters.fields).length);
  const availableFieldFacets = library.field_facets.filter((field) => Object.hasOwn(filters.fields, field.key) || field.values.length > 0);
  const sections = [
    { id: 'all' as const, label: 'All assets', icon: Images, count: library.asset_count },
    { id: 'favorites' as const, label: 'Favorites', icon: Star, count: library.favorite_count },
    { id: 'shared' as const, label: 'Shared links', icon: Link, count: library.shared_count },
    { id: 'trash' as const, label: 'Trash', icon: Trash2, count: library.trash_count },
  ];

  return <div className="app-shell">
    {sidebarOpen && <button className="sidebar-scrim" aria-label="Close navigation" onClick={() => setSidebarOpen(false)} />}
    <aside className={`sidebar ${sidebarOpen ? 'is-open' : ''}`} aria-label="Library navigation">
      <div className="sidebar-brand"><Brand /><IconButton title="Close navigation" className="icon-button mobile-only" onClick={() => setSidebarOpen(false)}><X size={18} /></IconButton></div>
      <div className="workspace-label"><span className="workspace-avatar">P</span><div><strong>Personal library</strong><span>Private workspace</span></div></div>
      <nav className="sidebar-scroll">
        <div className="nav-group"><h2>Library</h2>{sections.map((section) => <button key={section.id} className={`nav-item ${filters.section === section.id && !filters.kind && !filters.collection ? 'active' : ''}`} onClick={() => navigate(section.id)}><section.icon size={17} /><span>{section.label}</span><small>{section.count}</small></button>)}</div>
        <div className="nav-group"><h2>File types</h2>{kinds.map((kind) => <button key={kind.id} className={`nav-item ${filters.kind === kind.id && filters.section === 'all' && !filters.collection ? 'active' : ''}`} onClick={() => navigate('all', kind.id)}><TypeIcon kind={kind.id} size={17} /><span>{kind.label}</span><small>{library.kinds[kind.id] ?? 0}</small></button>)}</div>
        <div className="nav-group"><div className="nav-heading"><h2>Collections</h2><IconButton title="Create collection" onClick={() => { setCollectionError(''); setCollectionName(''); setNewCollection(true); }}><Plus size={16} /></IconButton></div>
          {library.collections.length === 0 && <button className="nav-item nav-empty" onClick={() => { setCollectionError(''); setCollectionName(''); setNewCollection(true); }}><FolderPlus size={17} /><span>New collection</span></button>}
          {library.collections.map((collection) => <button key={collection.id} className={`nav-item ${filters.collection === collection.id ? 'active' : ''}`} onClick={() => navigate('all', '', collection.id)} title={collection.name}><Folder size={17} /><span>{collection.name}</span><small>{collection.count}</small></button>)}
        </div>
        {library.tags.length > 0 && <div className="nav-group"><h2>Tags</h2>{library.tags.slice(0, 8).map((tag) => <button key={tag.name} title={tag.name} className={`nav-item ${filters.tag === tag.name ? 'active' : ''}`} onClick={() => { change({ tag: filters.tag === tag.name ? '' : tag.name }); setSidebarOpen(false); }}><Tag size={15} /><span>{tag.name}</span><small>{tag.count}</small></button>)}</div>}
      </nav>
      <footer className="sidebar-footer"><div className="storage-status"><HardDrive size={17} /><div><strong>{formatBytes(library.original_bytes)}</strong><span>{library.version_count} original{library.version_count === 1 ? '' : 's'}</span></div><IconButton title="Library settings" onClick={() => setSettingsOpen(true)}><Settings2 size={17} /></IconButton></div><div className="connection-status"><span className={libraryError ? 'connection-dot offline' : 'connection-dot'} />{libraryError ? 'Connection interrupted' : 'Private library'}<span className="mono">v{session.version}</span></div></footer>
    </aside>
    <main className="main-workspace" onDragOver={(event) => { if (event.dataTransfer.types.includes('Files')) { event.preventDefault(); setDragging(true); } }}
      onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false); }}
      onDrop={(event) => { event.preventDefault(); setDragging(false); if (event.dataTransfer.files.length) { if (event.dataTransfer.files.length > 100) notify('Choose at most 100 files per batch', true); else setUploadFiles(Array.from(event.dataTransfer.files)); } }}>
      <header className="topbar"><IconButton title="Open navigation" className="icon-button mobile-only" onClick={() => setSidebarOpen(true)}><Menu size={21} /></IconButton>
        <div className="breadcrumb"><span>Library</span><ChevronRight size={13} /><strong title={title}>{title}</strong></div>
        <div className="search-box"><Search size={17} /><input ref={searchInput} type="search" aria-label="Search assets" placeholder="Search your library" value={filters.query} onChange={(event) => { const value = event.target.value; setOffset(0); setSelectedIDs(new Set()); setFilters((previous) => ({ ...previous, query: value })); }} />{filters.query && <IconButton title="Clear search" onClick={() => change({ query: '' })}><X size={14} /></IconButton>}</div>
        <button className="button primary upload-button" aria-label="Upload files" onClick={() => setUploadFiles([])}><Upload size={17} /><span>Upload files</span></button>
      </header>
      <div className="library-content">
        <div className="page-heading"><div><span className="eyebrow">CREATIVE WORKSPACE</span><h1>{title}</h1><p><span>{page.total} asset{page.total === 1 ? '' : 's'}</span><span className="heading-separator" />{filters.section === 'trash' ? 'Originals retained' : `${formatBytes(library.original_bytes)} in library`}</p></div>
          {activeCollection && <IconButton title="Delete collection" onClick={() => setDeleteCollection(true)}><Trash2 size={18} /></IconButton>}
        </div>
        <div className="library-toolbar"><div className="filter-controls">
          <label className="select-control"><TypeIcon kind={filters.kind || 'other'} size={16} /><select aria-label="Filter by file type" value={filters.kind} onChange={(event) => change({ kind: event.target.value })}><option value="">All formats</option>{kinds.map((kind) => <option key={kind.id} value={kind.id}>{kind.label}</option>)}</select></label>
          <label className="select-control"><Tag size={15} /><select aria-label="Filter by tag" value={filters.tag} onChange={(event) => change({ tag: event.target.value })}><option value="">All tags</option>{library.tags.map((tag) => <option key={tag.name} value={tag.name}>{tag.name} ({tag.count})</option>)}</select></label>
          {library.field_facets.length > 0 && <button className={`button compact field-filter-toggle ${Object.keys(filters.fields).length ? 'active' : ''}`} aria-expanded={fieldsOpen} onClick={() => setFieldsOpen((previous) => !previous)}><SlidersHorizontal size={14} />Fields{Object.keys(filters.fields).length ? ` (${Object.keys(filters.fields).length})` : ''}</button>}
          <IconButton title="Filter by date" className={`icon-button filter-date ${dateOpen || filters.after || filters.before ? 'active' : ''}`} onClick={() => setDateOpen(!dateOpen)} aria-expanded={dateOpen}><CalendarDays size={17} /></IconButton>
          {hasFilters && <button className="text-button clear-filters" onClick={() => change({ query: '', tag: '', fields: {}, after: '', before: '' })}><X size={13} />Clear</button>}
        </div><div className="view-controls"><label className="sort-control"><ArrowDownWideNarrow size={16} /><select aria-label="Sort assets" value={filters.sort} onChange={(event) => change({ sort: event.target.value })}><option value="newest">Newest first</option><option value="oldest">Oldest first</option><option value="name">Name A-Z</option><option value="size">Largest first</option><option value="updated">Recently updated</option></select></label>
          <div className="view-switch" role="group" aria-label="Asset layout"><IconButton title="Grid view" aria-pressed={mode === 'grid'} onClick={() => setMode('grid')}><Grid2X2 size={17} /></IconButton><IconButton title="List view" aria-pressed={mode === 'list'} onClick={() => setMode('list')}><List size={19} /></IconButton></div></div></div>
        {fieldsOpen && <div className="field-filters" aria-label="Custom field filters">
          {Object.entries(filters.fields).map(([key, value]) => {
            const facet = library.field_facets.find((field) => field.key === key);
            return <div className="field-filter-row" key={key}>
              <label>Field<select aria-label={`Custom field ${key}`} value={key} onChange={(event) => changeFieldKey(key, event.target.value)}>{availableFieldFacets.map((field) => <option key={field.key} value={field.key} disabled={field.key !== key && Object.hasOwn(filters.fields, field.key)}>{field.key}</option>)}</select></label>
              <label>Value<input aria-label={`Value for ${key}`} list={`field-values-${encodeURIComponent(key)}`} maxLength={1000} value={value} onChange={(event) => change({ fields: { ...filters.fields, [key]: event.target.value } })} /><datalist id={`field-values-${encodeURIComponent(key)}`}>{facet?.values.map((item) => <option key={item.value} value={item.value} label={`${item.count} assets`} />)}</datalist></label>
              <IconButton title={`Remove field filter ${key}`} onClick={() => { const fields = { ...filters.fields }; delete fields[key]; change({ fields }); }}><X size={15} /></IconButton>
            </div>;
          })}
          <button className="text-button" disabled={Object.keys(filters.fields).length >= Math.min(10, availableFieldFacets.length)} onClick={addFieldFilter}><Plus size={14} />Add field filter</button>
        </div>}
        {dateOpen && <div className="date-filters"><SlidersHorizontal size={16} /><label>From<input type="date" aria-label="Imported from" value={filters.after} max={filters.before || undefined} onChange={(event) => change({ after: event.target.value })} /></label><label>To<input type="date" aria-label="Imported to" value={filters.before} min={filters.after || undefined} onChange={(event) => change({ before: event.target.value })} /></label><button className="text-button" onClick={() => change({ after: '', before: '' })}>Reset</button></div>}
        {selectedIDs.size > 0 && <div className="selection-toolbar"><IconButton title="Clear selection" onClick={() => setSelectedIDs(new Set())}><X size={16} /></IconButton><strong>{selectedIDs.size} selected</strong><div className="selection-actions">{filters.section === 'trash' ? <button className="button compact" onClick={() => void run(() => bulk('restore'))}><RotateCcw size={15} />Restore</button> : <><button className="button compact" aria-label="Add to collection" disabled={!library.collections.length} onClick={() => { setCollectionTarget(library.collections[0]?.id ?? ''); setCollectionError(''); setBulkCollection(true); }}><FolderPlus size={15} /><span>Add to collection</span></button><IconButton title="Move selected to trash" onClick={() => setBulkTrash(true)}><Trash2 size={17} /></IconButton></>}</div></div>}
        {libraryError && <div className="error-banner" role="alert"><CircleAlert size={17} /><span>{libraryError}</span><button className="text-button" onClick={() => refresh()}>Retry</button></div>}
        {storageError && <div className="error-banner" role="alert"><HardDrive size={17} /><span>Storage status unavailable: {storageError}</span></div>}
        {library.storage && library.storage.state !== 'ok' && <div className="error-banner storage-warning" role="alert"><HardDrive size={17} /><span>Storage {library.storage.state === 'critical' ? 'critical' : 'warning'}: {formatBytes(library.storage.available_bytes)} available, {library.storage.used_percent.toFixed(1)}% used.{library.storage.state === 'critical' ? ' New uploads are paused.' : ''}</span></div>}
        <div className={`asset-results ${loading ? 'is-loading' : ''}`} aria-busy={loading}>
          {error ? <div className="empty-state"><CircleAlert size={36} strokeWidth={1.4} /><h2>Library unavailable</h2><p>{error}</p><button className="button" onClick={() => refresh()}><RotateCcw size={16} />Retry</button></div>
            : loading && page.items.length === 0 ? <div className="asset-grid skeleton-grid" aria-label="Loading assets">{Array.from({ length: 8 }, (_, index) => <div className="skeleton-card" key={index}><div /><span /><small /></div>)}</div>
            : page.items.length ? <AssetGrid assets={page.items} mode={mode} selected={selectedIDs} onSelect={setSelected} onToggle={toggle} onToggleAll={() => setSelectedIDs(page.items.every((asset) => selectedIDs.has(asset.id)) ? new Set() : new Set(page.items.map((asset) => asset.id)))} onFavorite={(asset) => void favorite(asset)} />
              : <div className="empty-state"><div className="empty-icon">{filters.section === 'trash' ? <Trash2 size={39} strokeWidth={1.2} /> : <Images size={42} strokeWidth={1.2} />}</div><h2>{hasFilters ? 'No matching assets' : filters.section === 'trash' ? 'Trash is empty' : filters.section === 'favorites' ? 'No favorites yet' : filters.section === 'shared' ? 'No shared assets' : activeCollection ? 'This collection is empty' : 'Your library, a clean slate'}</h2>
                {hasFilters ? <button className="button" onClick={() => change({ query: '', tag: '', fields: {}, after: '', before: '' })}><X size={15} />Clear filters</button> : filters.section === 'all' ? <button className="button primary" onClick={() => setUploadFiles([])}><Plus size={17} />Import your first assets</button> : null}</div>}
        </div>
        {page.total > 0 && <footer className="pagination"><span>Showing {page.offset + 1}-{Math.min(page.offset + page.items.length, page.total)} of {page.total}</span><div><IconButton title="Previous page" disabled={loading || offset === 0} onClick={() => { setOffset(Math.max(0, offset - 60)); setSelectedIDs(new Set()); }}><ArrowLeft size={16} /></IconButton><span className="mono">{Math.floor(offset / 60) + 1} / {Math.max(1, Math.ceil(page.total / 60))}</span><IconButton title="Next page" disabled={loading || offset + 60 >= page.total} onClick={() => { setOffset(offset + 60); setSelectedIDs(new Set()); }}><ArrowRight size={16} /></IconButton></div></footer>}
      </div>
      {dragging && <div className="drop-overlay"><div><CloudUpload size={52} strokeWidth={1.3} /><h2>Drop assets here</h2></div></div>}
    </main>
    {selected && <Inspector key={selected.id} asset={selected} library={library} maxBytes={session.max_upload_bytes} onClose={() => setSelected(null)} onChanged={refresh} onOpen={setSelected} notify={notify} />}
    {uploadFiles !== null && <UploadDialog initialFiles={uploadFiles} collectionID={filters.collection} maxBytes={session.max_upload_bytes} onClose={() => setUploadFiles(null)} onComplete={() => refresh()} />}
    {newCollection && <Modal title="New collection" onClose={() => setNewCollection(false)} dismissible={!collectionBusy}>
      <form onSubmit={async (event) => { event.preventDefault(); setCollectionBusy(true); setCollectionError(''); try {
        const collection = await api<Collection>('/api/collections', { method: 'POST', body: JSON.stringify({ name: collectionName }) });
        setNewCollection(false); refresh(); navigate('all', '', collection.id); notify('Collection created');
      } catch (failure) { setCollectionError(errorMessage(failure)); } finally { setCollectionBusy(false); } }}><div className="modal-body"><label>Collection name<input autoFocus value={collectionName} onChange={(event) => setCollectionName(event.target.value)} required maxLength={100} placeholder="Untitled collection" disabled={collectionBusy} /></label>{collectionError && <p role="alert" className="inline-error">{collectionError}</p>}</div><footer className="modal-footer"><button type="button" className="button" onClick={() => setNewCollection(false)} disabled={collectionBusy}>Cancel</button><button className="button primary" disabled={collectionBusy}><FolderPlus size={16} />Create collection</button></footer></form>
    </Modal>}
    {deleteCollection && activeCollection && <Confirm title="Delete collection?" message={`Delete "${activeCollection.name}"? Assets will stay in your library.`} action="Delete collection" onClose={() => setDeleteCollection(false)} onConfirm={async () => { await api(`/api/collections/${activeCollection.id}`, { method: 'DELETE' }); navigate('all'); refresh(); notify('Collection deleted'); }} />}
    {bulkTrash && <Confirm title="Move selected assets to trash?" message="Shared links for these assets will be revoked. Originals and version history will be retained." action="Move to trash" onClose={() => setBulkTrash(false)} onConfirm={() => bulk('trash')} />}
    {bulkCollection && <Modal title="Add to collection" onClose={() => setBulkCollection(false)} dismissible={!collectionBusy}><form onSubmit={async (event) => { event.preventDefault(); setCollectionBusy(true); setCollectionError(''); try { await bulk('collection'); setBulkCollection(false); } catch (failure) { setCollectionError(errorMessage(failure)); } finally { setCollectionBusy(false); } }}><div className="modal-body"><label>Collection<select value={collectionTarget} onChange={(event) => setCollectionTarget(event.target.value)} required>{library.collections.map((collection) => <option key={collection.id} value={collection.id}>{collection.name}</option>)}</select></label>{collectionError && <p role="alert" className="inline-error">{collectionError}</p>}</div><footer className="modal-footer"><button type="button" className="button" onClick={() => setBulkCollection(false)} disabled={collectionBusy}>Cancel</button><button className="button primary" disabled={collectionBusy}><FolderPlus size={16} />Add assets</button></footer></form></Modal>}
    {settingsOpen && <Modal className="settings-modal" title="Settings" onClose={() => setSettingsOpen(false)}>
      <div className="settings-layout">
        <div className="settings-tabs" role="tablist" aria-label="Settings sections" aria-orientation="vertical" onKeyDown={handleSettingsTabKeyDown}>
          <button type="button" id="settings-tab-metadata" className="settings-tab" role="tab" aria-selected={settingsTab === 'metadata'} aria-controls="settings-panel-metadata" tabIndex={settingsTab === 'metadata' ? 0 : -1} onClick={() => setSettingsTab('metadata')}><HardDrive size={16} />Metadata</button>
          {import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' && <button type="button" id="settings-tab-storage" className="settings-tab" role="tab" aria-selected={settingsTab === 'storage'} aria-controls="settings-panel-storage" tabIndex={settingsTab === 'storage' ? 0 : -1} onClick={() => setSettingsTab('storage')}><FolderOpen size={16} />Local Storage</button>}
          {import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' && <button type="button" id="settings-tab-cloud" className="settings-tab" role="tab" aria-selected={settingsTab === 'cloud'} aria-controls="settings-panel-cloud" tabIndex={settingsTab === 'cloud' ? 0 : -1} onClick={() => setSettingsTab('cloud')}><Cloud size={16} />Cloud Sync</button>}
        </div>
        <div className="settings-panel" role="tabpanel" id={`settings-panel-${settingsTab}`} aria-labelledby={`settings-tab-${settingsTab}`} tabIndex={0}>
          {settingsTab === 'metadata' ? <div className="settings-metadata"><dl><dt>Version</dt><dd className="mono">{session.version}</dd><dt>Assets</dt><dd>{library.asset_count}</dd><dt>Originals</dt><dd>{library.version_count}</dd><dt>Original size</dt><dd>{formatBytes(library.original_bytes)}</dd><dt>Upload limit</dt><dd>{formatBytes(session.max_upload_bytes)}</dd>{library.storage && <><dt>Disk available</dt><dd>{formatBytes(library.storage.available_bytes)}</dd><dt>Disk usage</dt><dd>{library.storage.used_percent.toFixed(1)}%</dd><dt>Storage status</dt><dd>{library.storage.state}</dd></>}</dl><a href={assetURL('/api/export')} className="button"><Download size={16} />Export metadata</a></div>
            : settingsTab === 'storage' && import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' ? <LocalStorageSettings />
              : import.meta.env.VITE_AXIOMDAM_DESKTOP === 'true' && <CloudSyncSettings />}
        </div>
      </div>
      <footer className="modal-footer">{import.meta.env.VITE_AXIOMDAM_DESKTOP !== 'true' && <button className="button" onClick={() => void run(async () => { await api('/api/session', { method: 'DELETE' }); onSignOut(); })}><LogOut size={16} />Sign out</button>}<button className="button primary" onClick={() => setSettingsOpen(false)}>Done</button></footer>
    </Modal>}
    {toast && <div className={`toast ${toast.error ? 'toast-error' : ''}`} role="status">{toast.error ? <CircleAlert size={18} /> : <Check size={18} />}<span>{toast.message}</span><IconButton title="Dismiss notification" onClick={() => setToast(null)}><X size={15} /></IconButton></div>}
  </div>;
}