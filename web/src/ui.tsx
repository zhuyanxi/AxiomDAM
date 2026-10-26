import { useEffect, useId, useRef, useState } from 'react';
import type { ButtonHTMLAttributes, ReactNode } from 'react';
import { Archive, AudioLines, Box, Clapperboard, File, FileImage, FileText, X } from 'lucide-react';
import { extension } from './lib';
import type { Kind, Version } from './types';

export function IconButton({ title, children, ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { title: string }) {
  return <button type="button" className="icon-button" aria-label={title} title={title} {...props}>{children}</button>;
}

export function Brand() {
  return <div className="brand"><img src="/favicon.svg" alt="" width="28" height="28" /><span>Axiom<span className="brand-light">DAM</span></span></div>;
}

export function TypeIcon({ kind, size = 24 }: { kind: string; size?: number }) {
  const icons = { image: FileImage, video: Clapperboard, audio: AudioLines, document: FileText, design: Box, archive: Archive, other: File };
  const Component = icons[kind as Kind] ?? File;
  return <Component size={size} strokeWidth={1.5} aria-hidden="true" />;
}

export function Visual({ version, source, className = '' }: { version: Version; source: string; className?: string }) {
  const [failed, setFailed] = useState(false);
  return <div className={`asset-visual kind-${version.kind} ${className}`}>
    {version.has_thumbnail && !failed
      ? <img src={source} alt={version.filename} loading="lazy" onError={() => setFailed(true)} />
      : <div className="file-visual"><TypeIcon kind={version.kind} size={42} /><span>{extension(version.filename)}</span></div>}
  </div>;
}

export function Preview({ version, thumbnail, file }: { version: Version; thumbnail: string; file: string }) {
  if (['video/mp4', 'video/webm'].includes(version.mime_type)) {
    return <div className="media-preview"><video src={file} controls preload="metadata" playsInline /></div>;
  }
  if (['audio/mpeg', 'audio/mp4', 'audio/wav', 'audio/ogg'].includes(version.mime_type)) {
    return <div className="audio-preview"><AudioLines size={48} strokeWidth={1.3} /><audio src={file} controls preload="metadata" /></div>;
  }
  return <Visual key={version.id} version={version} source={thumbnail} className="detail-visual" />;
}

export function Modal({ title, children, onClose, className = '', dismissible = true }: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  className?: string;
  dismissible?: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useId();
  useEffect(() => {
    const element = dialog.current;
    if (!element?.open) element?.showModal();
    return () => element?.close();
  }, []);
  return <dialog ref={dialog} className={`modal ${className}`} aria-labelledby={heading}
    onCancel={(event) => { event.preventDefault(); if (dismissible) onClose(); }}
    onPointerDown={(event) => {
      if (event.target !== event.currentTarget || !dismissible) return;
      const bounds = event.currentTarget.getBoundingClientRect();
      if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) onClose();
    }}>
    <div className="modal-surface">
      <header className="modal-header"><h2 id={heading}>{title}</h2><IconButton title="Close dialog" onClick={onClose} disabled={!dismissible}><X size={19} /></IconButton></header>
      {children}
    </div>
  </dialog>;
}

export function Confirm({ title, message, action, onClose, onConfirm }: {
  title: string; message: string; action: string; onClose: () => void; onConfirm: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  return <Modal title={title} onClose={onClose} dismissible={!busy} className="confirm-modal">
    <div className="modal-body"><p>{message}</p>{error && <p className="inline-error" role="alert">{error}</p>}</div>
    <footer className="modal-footer"><button className="button" onClick={onClose} disabled={busy}>Cancel</button>
      <button className="button danger" disabled={busy} onClick={async () => {
        setBusy(true);
        try { await onConfirm(); onClose(); } catch (failure) { setError(failure instanceof Error ? failure.message : 'Request failed'); }
        finally { setBusy(false); }
      }}>{busy ? 'Working...' : action}</button></footer>
  </Modal>;
}