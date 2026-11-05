import { useEffect, useState } from 'react';
import { Check, Cloud, Download, LoaderCircle, RefreshCw, ShieldCheck, Upload } from 'lucide-react';
import { api } from './api';
import { errorMessage, formatDate } from './lib';
import { Confirm } from './ui';

interface CloudSettings {
  enabled: boolean;
  bucket: string;
  region: string;
  prefix: string;
  profile: string;
  auto_sync: boolean;
}

interface CloudStatus {
  enabled: boolean;
  phase: string;
  message: string;
  last_sync_at: string;
  last_error: string;
  generation: string;
  local_revision: number;
  remote_revision: number;
  conflict: boolean;
  upload_blobs: number;
  download_blobs: number;
}

type ConfirmMode = 'upload' | 'download';

const emptySettings: CloudSettings = { enabled: false, bucket: '', region: '', prefix: 'axiomdam', profile: '', auto_sync: false };

export function CloudSyncSettings() {
  const [settings, setSettings] = useState<CloudSettings>(emptySettings);
  const [status, setStatus] = useState<CloudStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [confirmMode, setConfirmMode] = useState<ConfirmMode | null>(null);
  const syncing = busy || status?.phase === 'connecting' || status?.phase === 'uploading' || status?.phase === 'downloading';

  async function refreshStatus(signal?: AbortSignal) {
    const current = await api<CloudStatus>('/api/cloud-sync/status', { signal });
    setStatus(current);
    return current;
  }

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([
      api<CloudSettings>('/api/cloud-sync/settings', { signal: controller.signal }),
      api<CloudStatus>('/api/cloud-sync/status', { signal: controller.signal }),
    ]).then(([saved, current]) => {
      if (!controller.signal.aborted) { setSettings(saved); setStatus(current); }
    }).catch((failure: unknown) => {
      if (!controller.signal.aborted) setError(errorMessage(failure));
    }).finally(() => { if (!controller.signal.aborted) setLoading(false); });
    const timer = window.setInterval(() => {
      if (!controller.signal.aborted) void refreshStatus(controller.signal).catch(() => undefined);
    }, 5000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, []);

  async function saveSettings() {
    setBusy(true); setError(''); setMessage('');
    try {
      await persistSettings();
      setMessage('Cloud sync settings saved on this computer');
      await refreshStatus();
    } catch (failure) { setError(errorMessage(failure)); }
    finally { setBusy(false); }
  }

  async function persistSettings() {
    const saved = await api<CloudSettings>('/api/cloud-sync/settings', { method: 'PUT', body: JSON.stringify(settings) });
    setSettings(saved);
    return saved;
  }

  async function testConnection() {
    setBusy(true); setError(''); setMessage('');
    try {
      await persistSettings();
      await api('/api/cloud-sync/test', { method: 'POST', body: '{}' });
      setMessage('S3 bucket connection verified');
    } catch (failure) { setError(errorMessage(failure)); }
    finally { setBusy(false); }
  }

  async function runSync(mode: 'auto' | ConfirmMode) {
    setBusy(true); setError(''); setMessage('');
    try {
      await persistSettings();
      const next = await api<CloudStatus>('/api/cloud-sync/run', {
        method: 'POST', body: JSON.stringify({ mode, confirm_replace: mode === 'download' }),
      });
      setStatus(next);
      setMessage(next.message);
    } catch (failure) {
      setError(errorMessage(failure));
      await refreshStatus().catch(() => undefined);
      throw failure;
    } finally { setBusy(false); }
  }

  return <section className="cloud-sync-settings" aria-label="AWS cloud sync settings">
    <div className="section-heading cloud-sync-heading"><h4><Cloud size={15} />Cloud sync</h4><span className={`cloud-sync-state ${status?.enabled ? 'is-enabled' : ''}`}>{status?.enabled ? 'Enabled' : 'Off'}</span></div>
    <p className="cloud-sync-description">Sync this local library with a private S3 bucket. Use the AWS credential chain or a named profile; access keys are never stored here.</p>
    <label className="checkbox-label"><input type="checkbox" checked={settings.enabled} disabled={loading || busy} onChange={(event) => setSettings({ ...settings, enabled: event.target.checked })} />Enable AWS sync</label>
    <div className="cloud-sync-fields">
      <label>S3 bucket<input autoComplete="off" value={settings.bucket} maxLength={63} placeholder="my-private-assets" disabled={loading || busy} onChange={(event) => setSettings({ ...settings, bucket: event.target.value })} /></label>
      <label>AWS region<input autoComplete="off" value={settings.region} maxLength={64} placeholder="us-west-2" disabled={loading || busy} onChange={(event) => setSettings({ ...settings, region: event.target.value })} /></label>
      <label>Object prefix<input autoComplete="off" value={settings.prefix} maxLength={512} placeholder="axiomdam" disabled={loading || busy} onChange={(event) => setSettings({ ...settings, prefix: event.target.value })} /></label>
      <label><span>AWS profile <span className="muted">(optional)</span></span><input autoComplete="off" value={settings.profile} maxLength={128} placeholder="default" disabled={loading || busy} onChange={(event) => setSettings({ ...settings, profile: event.target.value })} /></label>
    </div>
    <label className="checkbox-label"><input type="checkbox" checked={settings.auto_sync} disabled={!settings.enabled || loading || busy} onChange={(event) => setSettings({ ...settings, auto_sync: event.target.checked })} />Automatically sync while AxiomDAM is open</label>
    <p className="cloud-sync-description">Auto sync checks every 45 seconds. Simultaneous edits on multiple computers pause with a conflict instead of overwriting either catalog.</p>
    {(error || status?.conflict) && <p className="inline-error" role="alert">{error || status?.last_error || status?.message}</p>}
    {message && <p className="cloud-sync-success" role="status"><Check size={14} />{message}</p>}
    {status?.last_sync_at && !status.last_sync_at.startsWith('0001-') && <p className="cloud-sync-last-sync">Last sync {formatDate(status.last_sync_at)} · {status.upload_blobs} uploaded · {status.download_blobs} downloaded</p>}
    <div className="cloud-sync-actions">
      <button className="button" disabled={!settings.enabled || busy || loading} onClick={() => void testConnection()}><ShieldCheck size={15} />Test connection</button>
      <button className="button primary" disabled={!settings.enabled || busy || loading} onClick={() => void saveSettings()}><Check size={15} />Save settings</button>
      <button className="button" disabled={!settings.enabled || busy || loading} onClick={() => void runSync('auto')}>
        {syncing ? <LoaderCircle size={15} className="sync-spinner" /> : <RefreshCw size={15} />}Sync now
      </button>
      <button className="button" disabled={!settings.enabled || busy || loading} onClick={() => setConfirmMode('upload')}><Upload size={15} />Upload this computer</button>
      <button className="button" disabled={!settings.enabled || busy || loading} onClick={() => setConfirmMode('download')}><Download size={15} />Download cloud copy</button>
    </div>
    <p className="cloud-sync-description">Sync requires S3 List/Get/Put permissions. Configure encryption on the bucket; the app does not delete remote generations or blobs. Back up the bucket and local library independently.</p>
    {confirmMode && <Confirm
      title={confirmMode === 'upload' ? 'Upload this catalog to S3?' : 'Replace this catalog from S3?'}
      message={confirmMode === 'upload'
        ? 'Publish this computer’s catalog as the latest cloud generation. If another device has published changes, the upload will stop with a conflict.'
        : 'Download the latest cloud catalog and replace this computer’s local catalog. A local recovery snapshot will be kept before replacement.'}
      action={confirmMode === 'upload' ? 'Upload catalog' : 'Download and replace'}
      onClose={() => setConfirmMode(null)}
      onConfirm={async () => { await runSync(confirmMode); setConfirmMode(null); }}
    />}
  </section>;
}