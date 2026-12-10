export interface Transfer {
  id: string;
  nickname: string;
  kind: 'text' | 'file';
  name: string;
  size: number;
  expires: string;
  codeExpires?: string;
  claims: number;
  maxClaims: number;
  autoApprove: boolean;
  state: 'created' | 'uploading' | 'scanning' | 'ready' | 'paused' | 'failed' | 'deleted';
}
export interface Owner { id: string; owner: string }
export interface Result { transfer: Transfer; code?: string; link?: string }
export interface Activity { type: string; at: string; recipient?: string; ip?: string }
export interface ApprovalRequest { id: string; recipient?: string }
export interface PendingTransfer { id: string; expires: string; pending: true }
export type Reception = (Transfer & { pending?: false }) | PendingTransfer;
export interface Snapshot { transfer: Transfer; events: Activity[]; approvals: ApprovalRequest[] }

export async function api<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, { credentials: 'same-origin', cache: 'no-store', ...init });
  if (response.status === 204) return undefined as T;
  const data = await response.json().catch(() => undefined);
  if (!response.ok || data === undefined) throw new Error(data?.error ?? 'network');
  return data as T;
}

export function json(data: object, signal?: AbortSignal): RequestInit {
  return { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data), signal };
}

export function auth(owner: Owner): HeadersInit { return { Authorization: `Bearer ${owner.owner}` }; }
export function ownerPath(owner: Owner) { return `/api/transfers/${owner.id}`; }

export function upload(owner: Owner, body: File | Blob, signal: AbortSignal, progress: (loaded: number, rate: number) => void) {
  return new Promise<Result>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const started = performance.now();
    let last = 0;
    const abort = () => xhr.abort();
    signal.addEventListener('abort', abort, { once: true });
    xhr.addEventListener('loadend', () => signal.removeEventListener('abort', abort), { once: true });
    xhr.upload.addEventListener('progress', ({ loaded }) => {
      const now = performance.now();
      if (now - last < 100 && loaded !== body.size) return;
      last = now;
      progress(loaded, loaded / Math.max(0.1, (now - started) / 1000));
    });
    xhr.upload.addEventListener('load', () => progress(body.size, 0));
    xhr.addEventListener('load', () => {
      try {
        const response = JSON.parse(xhr.responseText);
        if (xhr.status < 200 || xhr.status >= 300) reject(new Error(response.error ?? 'network'));
        else resolve(response as Result);
      } catch {
        reject(new Error('network'));
      }
    });
    xhr.addEventListener('error', () => reject(new Error('network')));
    xhr.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
    xhr.open('PUT', `${ownerPath(owner)}/content`);
    xhr.setRequestHeader('Authorization', `Bearer ${owner.owner}`);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    if (signal.aborted) {
      signal.removeEventListener('abort', abort);
      reject(new DOMException('Aborted', 'AbortError'));
    } else xhr.send(body);
  });
}

export async function readEvents(owner: Owner, signal: AbortSignal, onSnapshot: (snapshot: Snapshot) => void) {
  let retry = 1000;
  while (!signal.aborted) {
    try {
      const response = await fetch(`${ownerPath(owner)}/events`, { headers: auth(owner), cache: 'no-store', signal });
      if ([401, 403, 404].includes(response.status)) return;
      if (!response.ok || !response.body) throw new Error('network');
      retry = 1000;
      const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
      let buffer = '';
      try {
        while (!signal.aborted) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += value;
          for (let split = buffer.indexOf('\n\n'); split !== -1; split = buffer.indexOf('\n\n')) {
            const event = buffer.slice(0, split);
            buffer = buffer.slice(split + 2);
            if (event.startsWith('data: ')) onSnapshot(JSON.parse(event.slice(6)) as Snapshot);
          }
          if (buffer.length > 65536) throw new Error('network');
        }
      } finally {
        await reader.cancel().catch(() => {});
        reader.releaseLock();
      }
    } catch {
      if (signal.aborted) return;
    }
    await new Promise<void>((done) => {
      const finish = () => { clearTimeout(timer); signal.removeEventListener('abort', finish); done(); };
      const timer = setTimeout(finish, retry);
      signal.addEventListener('abort', finish, { once: true });
    });
    retry = Math.min(retry * 2, 15000);
  }
}
