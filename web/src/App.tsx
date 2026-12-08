import { useEffect, useEffectEvent, useState } from 'react';
import { ArrowRight, Download, KeyRound, LockKeyhole, RotateCcw } from 'lucide-react';
import { api, APIError } from './api';
import { assetURL, errorMessage, extension, formatBytes, formatDate } from './lib';
import type { PublicShare, Session } from './types';
import { Brand, Preview } from './ui';
import { Workbench } from './Workbench';

export function App() {
  const match = /^\/s\/([^/]+)$/.exec(window.location.pathname);
  return match ? <SharePage token={match[1]} /> : <PrivateApp />;
}

function PrivateApp() {
  const [session, setSession] = useState<Session | null | undefined>(undefined);
  const [message, setMessage] = useState('');
  const expired = useEffectEvent(() => {
    if (session) setMessage('Your session has expired. Sign in again');
    setSession(null);
  });
  useEffect(() => {
    const controller = new AbortController();
    const onUnauthorized = () => expired();
    window.addEventListener('axiomdam:unauthorized', onUnauthorized);
    api<Session>('/api/session', { signal: controller.signal }).then(setSession).catch((failure: unknown) => {
      if (!controller.signal.aborted) {
        setSession(null);
        if (!(failure instanceof APIError && failure.status === 401)) setMessage(errorMessage(failure));
      }
    });
    return () => { controller.abort(); window.removeEventListener('axiomdam:unauthorized', onUnauthorized); };
  }, []);
  if (session === undefined) return <div className="boot-screen" aria-busy="true"><Brand /><div className="loading-line" /></div>;
  if (session) return <Workbench session={session} onSignOut={() => { setMessage(''); setSession(null); }} />;
  return <Login message={message} onSignedIn={setSession} />;
}

function Login({ message, onSignedIn }: { message: string; onSignedIn: (session: Session) => void }) {
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  return <main className="login-screen"><div className="login-top"><Brand /><span className="private-mark"><LockKeyhole size={14} />Private library</span></div>
    <div className="login-form-wrap"><div className="login-symbol"><KeyRound size={30} strokeWidth={1.5} /></div><span className="eyebrow">AXIOMDAM</span><h1>Welcome to your library.</h1>
      <form onSubmit={async (event) => { event.preventDefault(); setBusy(true); setError(''); try {
        onSignedIn(await api<Session>('/api/session', { method: 'POST', body: JSON.stringify({ token: key }) }));
        setKey('');
      } catch (failure) { setError(errorMessage(failure)); } finally { setBusy(false); } }}>
        <label htmlFor="access-key">Access key</label><input id="access-key" type="password" value={key} autoComplete="current-password" autoFocus required minLength={32} maxLength={1024} placeholder="Enter your access key" disabled={busy} onChange={(event) => setKey(event.target.value)} />
        {(error || message) && <p className="inline-error" role="alert">{error || message}</p>}
        <button className="button primary" disabled={busy}>{busy ? 'Signing in...' : 'Open library'}<ArrowRight size={17} /></button>
      </form>
    </div><footer className="login-footer"><span>Your files. Your library.</span><span>AxiomDAM</span></footer>
  </main>;
}

export function SharePage({ token }: { token: string }) {
  const [share, setShare] = useState<PublicShare | null>(null);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const base = `/api/public/shares/${encodeURIComponent(token)}`;
  const fileBase = assetURL(base);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    api<PublicShare>(base, { signal: controller.signal }).then(setShare).catch((failure: unknown) => {
      if (!controller.signal.aborted) setError(failure instanceof APIError && failure.status === 404 ? 'This link has expired, was revoked, or is unavailable' : errorMessage(failure));
    });
    return () => controller.abort();
  }, [base, revision]);
  return <div className="share-page"><header className="share-topbar"><Brand /><a href="/" className="text-button">Open library<ArrowRight size={15} /></a></header>
    {error ? <main className="empty-state share-empty"><LockKeyhole size={40} strokeWidth={1.3} /><h1>Link unavailable</h1><p role="alert">{error}</p><button className="button" onClick={() => setRevision(revision + 1)}><RotateCcw size={16} />Try again</button></main>
      : !share ? <main className="boot-screen" aria-busy="true"><div className="loading-line" /><span>Loading shared asset</span></main>
        : <main className="shared-asset"><div className="shared-heading"><div><span className="eyebrow">SHARED ASSET / VERSION {share.version.number}</span><h1>{share.title}</h1><p>{share.version.filename}</p></div><a className="button primary" href={`${fileBase}/file?download=1`}><Download size={17} />Download original</a></div>
          <Preview version={share.version} thumbnail={`${fileBase}/thumbnail`} file={`${fileBase}/file`} />
          <div className="shared-details"><div><span>Format</span><strong>{extension(share.version.filename)}</strong></div><div><span>Size</span><strong>{formatBytes(share.version.size)}</strong></div>{share.version.width > 0 && <div><span>Dimensions</span><strong>{share.version.width} x {share.version.height}</strong></div>}<div><span>Link expires</span><strong>{formatDate(share.expires_at)}</strong></div></div>
        </main>}
  </div>;
}