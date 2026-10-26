import type { UploadResult } from './types';

export class APIError extends Error {
  constructor(public status: number, message: string) {
    super(message);
    this.name = 'APIError';
  }
}

export async function api<Result>(path: string, options: RequestInit = {}): Promise<Result> {
  const headers = new Headers(options.headers);
  if (options.body) headers.set('Content-Type', 'application/json');
  const response = await fetch(path, { ...options, headers, credentials: 'same-origin' });
  if (!response.ok) {
    const body = await response.json().catch(() => null);
    if (response.status === 401) window.dispatchEvent(new Event('axiomdam:unauthorized'));
    throw new APIError(response.status, body?.error?.message ?? `Request failed (${response.status})`);
  }
  if (response.status === 204) return undefined as Result;
  return response.json() as Promise<Result>;
}

export function uploadAsset(file: File, options: {
  versionOf?: string;
  collectionID?: string;
  signal: AbortSignal;
  onProgress: (percentage: number) => void;
}): Promise<UploadResult> {
  return new Promise((resolve, reject) => {
    if (options.signal.aborted) {
      reject(new DOMException('Upload cancelled', 'AbortError'));
      return;
    }
    const request = new XMLHttpRequest();
    const path = options.versionOf ? `/api/assets/${options.versionOf}/versions` : '/api/assets';
    request.open('POST', `${path}${options.collectionID ? `?collection_id=${options.collectionID}` : ''}`);
    request.responseType = 'json';
    request.timeout = 15 * 60 * 1000;
    const cancel = () => request.abort();
    const cleanup = () => options.signal.removeEventListener('abort', cancel);
    options.signal.addEventListener('abort', cancel, { once: true });
    request.upload.onprogress = (event) => {
      if (event.lengthComputable) options.onProgress(Math.min(99, Math.round(event.loaded / event.total * 100)));
    };
    request.onload = () => {
      cleanup();
      if (request.status >= 200 && request.status < 300) resolve(request.response as UploadResult);
      else {
        if (request.status === 401) window.dispatchEvent(new Event('axiomdam:unauthorized'));
        reject(new APIError(request.status, request.response?.error?.message ?? 'Upload failed'));
      }
    };
    request.onerror = () => { cleanup(); reject(new Error('Connection lost. The file can be retried safely')); };
    request.ontimeout = () => { cleanup(); reject(new Error('Upload timed out. Try again')); };
    request.onabort = () => { cleanup(); reject(new DOMException('Upload cancelled', 'AbortError')); };
    const body = new FormData();
    body.append('file', file);
    request.send(body);
  });
}