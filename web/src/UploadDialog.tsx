import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { Check, CircleAlert, FileUp, RotateCcw, Upload, X } from 'lucide-react';
import { uploadAsset } from './api';
import { errorMessage, formatBytes } from './lib';
import { IconButton, Modal } from './ui';

interface Job {
  file: File;
  status: 'waiting' | 'uploading' | 'done' | 'duplicate' | 'error' | 'cancelled';
  progress: number;
  error?: string;
}

export function UploadDialog({ initialFiles, collectionID, maxBytes, onClose, onComplete }: {
  initialFiles: File[]; collectionID: string; maxBytes: number; onClose: () => void; onComplete: () => void;
}) {
  const [batch, setBatch] = useState(initialFiles);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const abort = useRef<AbortController | null>(null);
  const completed = useEffectEvent(onComplete);

  useEffect(() => {
    if (!batch.length) return;
    const controller = new AbortController();
    abort.current = controller;
    let mounted = true;
    setJobs(batch.map((file) => ({ file, status: 'waiting', progress: 0 })));
    setRunning(true);
    const update = (index: number, change: Partial<Job>) => {
      if (mounted) setJobs((previous) => previous.map((job, position) => position === index ? { ...job, ...change } : job));
    };
    async function run() {
      for (const [index, file] of batch.entries()) {
        if (controller.signal.aborted) { update(index, { status: 'cancelled' }); continue; }
        if (file.size > maxBytes || file.size === 0) {
          update(index, { status: 'error', error: file.size === 0 ? 'File is empty' : `Exceeds ${formatBytes(maxBytes)} limit` });
          continue;
        }
        update(index, { status: 'uploading' });
        try {
          const result = await uploadAsset(file, { collectionID, signal: controller.signal, onProgress: (progress) => update(index, { progress }) });
          update(index, { status: result.duplicate ? 'duplicate' : 'done', progress: 100,
            error: result.asset.deleted_at ? 'Already in trash' : undefined });
        } catch (failure) {
          update(index, { status: controller.signal.aborted ? 'cancelled' : 'error', error: errorMessage(failure) });
        }
      }
      if (mounted) { setRunning(false); completed(); }
    }
    void run();
    return () => { mounted = false; controller.abort(); };
  }, [batch, maxBytes, collectionID]);

  function choose(files: FileList | File[]) {
    if (files.length > 100) { setError('Choose at most 100 files per batch'); return; }
    setError('');
    setBatch(Array.from(files));
  }

  const successes = jobs.filter((job) => job.status === 'done' || job.status === 'duplicate').length;
  const failures = jobs.filter((job) => job.status === 'error' || job.status === 'cancelled');
  return <Modal title="Import assets" onClose={onClose} dismissible={!running} className="upload-modal">
    <div className="modal-body">
      <input ref={input} className="visually-hidden" type="file" multiple aria-label="Choose files to upload" disabled={running}
        onChange={(event) => { if (event.target.files?.length) choose(event.target.files); event.target.value = ''; }} />
      {!jobs.length ? <button className="file-drop" onClick={() => input.current?.click()}
        onDragOver={(event) => event.preventDefault()}
        onDrop={(event) => { event.preventDefault(); choose(event.dataTransfer.files); }}>
        <FileUp size={38} strokeWidth={1.3} /><strong>Choose files</strong><span>Up to {formatBytes(maxBytes)} per file</span>
      </button> : <>
        <div className="upload-summary"><span>{running ? 'Importing assets' : `${successes} of ${jobs.length} imported`}</span>
          <span className="mono">{formatBytes(batch.reduce((sum, file) => sum + file.size, 0))}</span></div>
        <ul className="upload-list">{jobs.map((job, index) => <li key={`${index}-${job.file.name}`} className={`upload-job ${job.status}`}>
          <div className="upload-job-icon">{job.status === 'done' || job.status === 'duplicate' ? <Check size={19} /> : job.status === 'error' ? <CircleAlert size={19} /> : <FileUp size={19} />}</div>
          <div className="upload-job-content"><strong title={job.file.name}>{job.file.name}</strong><span>{job.error ?? (job.status === 'duplicate' ? 'Already in library' : job.status === 'done' ? 'Imported' : job.status === 'uploading' ? (job.progress >= 99 ? 'Processing...' : `${job.progress}%`) : job.status === 'cancelled' ? 'Cancelled' : 'Waiting')}</span>
            {job.status === 'uploading' && <progress value={job.progress} max={100} aria-label={`Uploading ${job.file.name}`} />}</div>
          <span className="mono muted">{formatBytes(job.file.size)}</span>
        </li>)}</ul>
      </>}
      {error && <p className="inline-error" role="alert">{error}</p>}
    </div>
    <footer className="modal-footer">
      {running ? <button className="button" onClick={() => abort.current?.abort()}><X size={16} />Cancel remaining</button> : <>
        {failures.length > 0 && <button className="button" onClick={() => setBatch(failures.map((job) => job.file))}><RotateCcw size={16} />Retry failed</button>}
        <button className="button" onClick={() => input.current?.click()}><Upload size={16} />Choose files</button>
        <button className="button primary" onClick={onClose}>Done</button>
      </>}
    </footer>
  </Modal>;
}

export function UploadTrigger({ onClick, disabled = false }: { onClick: () => void; disabled?: boolean }) {
  return <IconButton title="Upload new version" onClick={onClick} disabled={disabled}><Upload size={17} /></IconButton>;
}