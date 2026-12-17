import type { Problem, Session } from './types';

/** The only place in the page that calls fetch. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field: string | undefined;
  constructor(status: number, problem: Partial<Problem>) {
    super(problem.detail ?? problem.title ?? `Request failed (${status})`);
    this.status = status;
    this.code = problem.code ?? 'unknown';
    this.field = problem.field;
  }
}

let csrf = '';

export function setCsrf(token: string): void {
  csrf = token;
}

async function toError(res: Response): Promise<ApiError> {
  let body: Partial<Problem> = {};
  try {
    body = (await res.json()) as Partial<Problem>;
  } catch {
    // Not JSON: keep the status only.
  }
  return new ApiError(res.status, body);
}

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';

export async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (method !== 'GET') headers['X-HB-CSRF'] = csrf;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) throw await toError(res);
  if (res.status === 204 || res.status === 202) return undefined as T;
  return (await res.json()) as T;
}

/** GET with If-None-Match: a 304 returns the cached value, so an unchanged list costs no body. */
export function etagCache<T>(path: string): () => Promise<T> {
  let etag = '';
  let last: T | undefined;
  return async () => {
    const headers: Record<string, string> = { Accept: 'application/json' };
    if (etag && last !== undefined) headers['If-None-Match'] = etag;
    const res = await fetch(path, { headers, credentials: 'same-origin' });
    if (res.status === 304 && last !== undefined) return last;
    if (!res.ok) throw await toError(res);
    etag = res.headers.get('ETag') ?? '';
    last = (await res.json()) as T;
    return last;
  };
}

let launchOpen: 'notifications' | null = null;

/** What the launch link asked the page to open. Only `notifications` is honoured. */
export function launchOpenTarget(): 'notifications' | null {
  return launchOpen;
}

/** Exchanges the launch token from the URL fragment, or reads the existing session. */
export async function openSession(): Promise<Session> {
  const fragment = new URLSearchParams(window.location.hash.slice(1));
  const token = fragment.get('t');
  if (window.location.pathname === '/auth/launch' && token) {
    // Read before the fragment is cleared from the address bar.
    launchOpen = fragment.get('open') === 'notifications' ? 'notifications' : null;
    history.replaceState(null, '', '/');
    await request<void>('POST', '/api/session', { launchToken: token });
  }
  const session = await request<Session>('GET', '/api/session');
  setCsrf(session.csrf);
  return session;
}

export interface OAuthFinish {
  code?: string;
  state?: string;
  error?: string;
}

/**
 * Reads GitHub's answer from /oauth/finish/ and clears it from the address bar before anything
 * else runs, so the code never stays in history. Null on any other page.
 */
export function takeOAuthFinish(): OAuthFinish | null {
  if (!window.location.pathname.startsWith('/oauth/finish')) return null;
  const q = new URLSearchParams(window.location.search);
  history.replaceState(null, '', '/');
  const pick = (k: string) => q.get(k) ?? undefined;
  return { code: pick('code'), state: pick('state'), error: pick('error') };
}
