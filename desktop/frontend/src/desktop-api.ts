import { DesktopService } from '../bindings/github.com/axiomdam/axiomdam/desktop/index.js';
import type { UploadResult } from '../../../web/src/types';

export class APIError extends Error {
  constructor(public status: number, message: string) {
    super(message);
    this.name = 'APIError';
  }
}

export async function api<Result>(path: string, options: RequestInit = {}): Promise<Result> {
  if (options.signal?.aborted) throw new DOMException('Request cancelled', 'AbortError');
  const body = typeof options.body === 'string' ? options.body : '';
  const response = await DesktopService.Request(options.method ?? 'GET', path, body);
  if (options.signal?.aborted) throw new DOMException('Request cancelled', 'AbortError');
  const result = response.body ? JSON.parse(response.body) as Result : undefined;
  if (response.status < 200 || response.status >= 300) {
    if (response.status === 401) window.dispatchEvent(new Event('axiomdam:unauthorized'));
    throw new APIError(response.status, (result as { error?: { message?: string } } | undefined)?.error?.message ?? `Request failed (${response.status})`);
  }
  if (path.endsWith('/shares') && options.method === 'POST' && result && typeof result === 'object' && 'url' in result) {
    const shared = result as { url: string };
    if (shared.url.startsWith('/')) shared.url = new URL(shared.url, window.location.href).toString();
  }
  return result as Result;
}

export async function uploadAsset(file: File, options: {
  versionOf?: string;
  collectionID?: string;
  signal: AbortSignal;
  onProgress: (percentage: number) => void;
}): Promise<UploadResult> {
  if (options.signal.aborted) throw new DOMException('Upload cancelled', 'AbortError');
  const uploadID = await DesktopService.UploadStart(file.name, options.collectionID ?? '', options.versionOf ?? '');
  try {
    const chunkSize = 256 * 1024;
    for (let offset = 0; offset < file.size; offset += chunkSize) {
      if (options.signal.aborted) throw new DOMException('Upload cancelled', 'AbortError');
      const chunk = new Uint8Array(await file.slice(offset, Math.min(file.size, offset + chunkSize)).arrayBuffer());
      await DesktopService.UploadChunk(uploadID, encodeBase64(chunk));
      options.onProgress(Math.min(99, Math.round(Math.min(file.size, offset + chunk.length) / file.size * 100)));
    }
    if (options.signal.aborted) throw new DOMException('Upload cancelled', 'AbortError');
    const response = await DesktopService.UploadFinish(uploadID);
    const result = response.body ? JSON.parse(response.body) as UploadResult & { error?: { message?: string } } : undefined;
    if (response.status < 200 || response.status >= 300 || !result) {
      throw new APIError(response.status, result?.error?.message ?? `Upload failed (${response.status})`);
    }
    options.onProgress(100);
    return result;
  } catch (error) {
    await DesktopService.UploadAbort(uploadID).catch(() => undefined);
    throw error;
  }
}

function encodeBase64(bytes: Uint8Array): string {
  let binary = '';
  for (let offset = 0; offset < bytes.length; offset += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(offset, Math.min(bytes.length, offset + 0x8000)));
  }
  return btoa(binary);
}