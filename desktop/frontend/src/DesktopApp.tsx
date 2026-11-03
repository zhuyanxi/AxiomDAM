import { useEffect, useState } from 'react';
import { AlertCircle, RotateCcw } from 'lucide-react';
import { APIError, api } from './desktop-api';
import { SharePage } from '../../../web/src/App';
import { Workbench } from '../../../web/src/Workbench';
import { Brand } from '../../../web/src/ui';
import type { Session } from '../../../web/src/types';
import { errorMessage } from '../../../web/src/lib';

export default function DesktopApp() {
  const share = /^\/s\/([^/]+)$/.exec(window.location.pathname);
  const [session, setSession] = useState<Session | null>(null);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (share) return;
    const controller = new AbortController();
    setError('');
    api<Session>('/api/session', { signal: controller.signal }).then(setSession).catch((failure: unknown) => {
      if (!controller.signal.aborted) {
        setSession(null);
        setError(failure instanceof APIError ? failure.message : errorMessage(failure));
      }
    });
    return () => controller.abort();
  }, [revision]);

  if (share) return <SharePage token={decodeURIComponent(share[1])} />;
  if (error) return <main className="boot-screen"><Brand /><div className="empty-state"><AlertCircle size={34} /><h2>Local library unavailable</h2><p role="alert">{error}</p><button className="button" onClick={() => setRevision((value) => value + 1)}><RotateCcw size={15} />Retry</button></div></main>;
  if (!session) return <div className="boot-screen" aria-busy="true"><Brand /><div className="loading-line" /></div>;
  return <Workbench session={session} onSignOut={() => undefined} />;
}

export { DesktopApp as App };