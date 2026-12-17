import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { launchOpenTarget, openSession } from './client';

const session = { csrf: 'c', version: '1' };

function stubFetch() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_url: string, init?: RequestInit) =>
      init?.method === 'POST'
        ? new Response(null, { status: 204 })
        : new Response(JSON.stringify(session), { status: 200 }),
    ),
  );
}

function visit(path: string) {
  history.replaceState(null, '', path);
}

beforeEach(stubFetch);
afterEach(() => {
  vi.unstubAllGlobals();
  visit('/');
});

describe('openSession', () => {
  it('reads open=notifications from the fragment before it is cleared', async () => {
    visit('/auth/launch#t=tok&open=notifications');
    await openSession();
    expect(launchOpenTarget()).toBe('notifications');
    expect(window.location.hash).toBe('');
    expect(window.location.pathname).toBe('/');
  });

  it('honours only the exact value notifications', async () => {
    for (const value of ['Notifications', 'settings', 'notifications ', '']) {
      visit(`/auth/launch#t=tok&open=${encodeURIComponent(value)}`);
      await openSession();
      expect(launchOpenTarget(), value).toBeNull();
    }
    visit('/auth/launch#t=tok');
    await openSession();
    expect(launchOpenTarget()).toBeNull();
  });
});
