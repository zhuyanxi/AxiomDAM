import { useEffect, useState } from 'react';
import { Check, FolderOpen, HardDrive, LoaderCircle, MoveRight } from 'lucide-react';
import { api } from './api';
import { errorMessage } from './lib';
import { Confirm } from './ui';

interface StorageLocation {
  directory: string;
  default_directory: string;
  environment_managed: boolean;
  previous_directory?: string;
}

export function LocalStorageSettings() {
  const [location, setLocation] = useState<StorageLocation | null>(null);
  const [directory, setDirectory] = useState('');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [confirmDirectory, setConfirmDirectory] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    api<StorageLocation>('/api/storage/location', { signal: controller.signal }).then((current) => {
      if (!controller.signal.aborted) {
        setLocation(current);
        setDirectory(current.directory);
      }
    }).catch((failure: unknown) => {
      if (!controller.signal.aborted) setError(errorMessage(failure));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, []);

  async function openDirectory() {
    setBusy(true);
    setError('');
    setMessage('');
    try {
      await api('/api/storage/open', { method: 'POST', body: '{}' });
      setMessage('Opened the current storage directory');
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setBusy(false);
    }
  }

  async function migrateDirectory() {
    setBusy(true);
    setError('');
    setMessage('');
    try {
      const current = await api<StorageLocation>('/api/storage/migrate', {
        method: 'POST',
        body: JSON.stringify({ directory: confirmDirectory }),
      });
      setLocation(current);
      setDirectory(current.directory);
      setMessage(current.previous_directory
        ? `Storage moved to ${current.directory}. The previous copy remains at ${current.previous_directory}.`
        : 'This is already the active storage directory.');
      setConfirmDirectory('');
    } catch (failure) {
      throw new Error(errorMessage(failure));
    } finally {
      setBusy(false);
    }
  }

  const environmentManaged = location?.environment_managed ?? false;
  const target = directory.trim();
  const unchanged = target === location?.directory;

  return <section className="local-storage-settings" aria-label="Local storage settings">
    <div className="section-heading local-storage-heading">
      <h4><HardDrive size={15} />Local storage</h4>
      <span className="muted">On this computer</span>
    </div>
    <p className="cloud-sync-description">Your catalog and original files are stored together in this directory.</p>
    <label className="local-storage-path-label">Storage directory
      <input className="local-storage-path mono" autoComplete="off" spellCheck={false} value={directory}
        maxLength={4096} disabled={loading || busy || environmentManaged}
        onChange={(event) => setDirectory(event.target.value)} />
    </label>
    {location && <p className="local-storage-default">Default directory: <code>{location.default_directory}</code></p>}
    {environmentManaged
      ? <p className="local-storage-note">This directory is controlled by <code>AXIOMDAM_DESKTOP_DATA_DIR</code> and cannot be changed in Settings.</p>
      : <p className="local-storage-note">Changing the directory copies the catalog and all Perkeep files. The destination must be empty; the current directory is kept as a backup.</p>}
    {(error || message) && <p className={error ? 'inline-error' : 'cloud-sync-success'} role={error ? 'alert' : 'status'}>
      {!error && <Check size={14} />}{error || message}
    </p>}
    <div className="local-storage-actions">
      <button className="button" disabled={loading || busy || !location} onClick={() => void openDirectory()}>
        {busy ? <LoaderCircle size={15} className="sync-spinner" /> : <FolderOpen size={15} />}Open current folder
      </button>
      <button className="button primary" disabled={loading || busy || environmentManaged || !target || unchanged}
        onClick={() => setConfirmDirectory(target)}><MoveRight size={15} />Move data and use this location</button>
    </div>
    {confirmDirectory && <Confirm
      title="Move local library?"
      message={`AxiomDAM will copy the catalog and original files to “${confirmDirectory}”, verify that it can reopen them, then use that directory. The destination must be empty. Your current directory will remain as a backup.`}
      action="Copy and switch"
      onClose={() => setConfirmDirectory('')}
      onConfirm={migrateDirectory}
    />}
  </section>;
}