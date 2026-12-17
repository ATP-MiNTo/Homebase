import { QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { takeOAuthFinish } from '../api/client';
import { makeQueryClient } from '../api/hooks';
import type { Accounts, Repo, Setup } from '../api/types';
import { AddFromGitHub } from './AddFromGitHub';
import { OAuthFinish } from './OAuthFinish';
import { SettingsDrawer } from './SettingsDrawer';

let calls: { method: string; url: string; body?: string }[] = [];
let setup: Setup;
let accounts: Accounts;
let repos: Repo[] | { status: number; code: string; detail: string };
let completeStatus = 204;

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });

beforeEach(() => {
  calls = [];
  setup = { configured: false, callbackUrl: 'http://127.0.0.1:4300/oauth/github/callback' };
  accounts = { github: { connected: false } };
  repos = [
    { owner: 'o', name: 'illusion', private: true, description: 'game' },
    { owner: 'o', name: 'room', private: false },
  ];
  completeStatus = 204;
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body as string | undefined });
      if (url === '/api/settings')
        return json({
          appsDir: '/apps',
          loginItem: { supported: false, enabled: false, current: false },
        });
      if (url === '/api/setup') return json(setup);
      if (url === '/api/accounts') return json(accounts);
      if (url.startsWith('/api/github/repos'))
        return Array.isArray(repos) ? json({ repos }) : json(repos, repos.status);
      if (url === '/api/oauth/complete')
        return completeStatus === 204
          ? new Response(null, { status: 204 })
          : json({ code: 'invalid_oauth_state', status: 400, title: 'x' }, 400);
      if (url === '/api/clone') return new Response(null, { status: 202 });
      return new Response(null, { status: 204 });
    }),
  );
});

afterEach(() => vi.unstubAllGlobals());

function wrap(ui: ReactNode) {
  return render(<QueryClientProvider client={makeQueryClient()}>{ui}</QueryClientProvider>);
}

describe('GitHub settings', () => {
  it('shows the callback URL and stores the GitHub App client', async () => {
    const user = userEvent.setup();
    wrap(<SettingsDrawer onClose={() => {}} />);
    expect(await screen.findByText(setup.callbackUrl)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Sign in with GitHub' })).toBeNull();
    await user.type(screen.getByLabelText('Client ID'), 'Iv1.abc');
    await user.type(screen.getByLabelText('Client secret'), 'shh');
    await user.click(screen.getByRole('button', { name: 'Save GitHub App' }));
    const put = calls.find((c) => c.method === 'PUT' && c.url === '/api/setup/github');
    expect(JSON.parse(put!.body!)).toEqual({ clientId: 'Iv1.abc', clientSecret: 'shh' });
  });

  it('offers sign-in once set up, takes a token, and signs out', async () => {
    setup = { ...setup, configured: true, clientId: 'Iv1.abc' };
    const user = userEvent.setup();
    const view = wrap(<SettingsDrawer onClose={() => {}} />);
    expect(await screen.findByRole('link', { name: 'Sign in with GitHub' })).toHaveAttribute(
      'href',
      '/oauth/github/start',
    );
    await user.type(screen.getByLabelText(/personal access token/), 'ghp_' + 'a'.repeat(30));
    await user.click(screen.getByRole('button', { name: 'Save token' }));
    expect(calls.some((c) => c.method === 'PUT' && c.url === '/api/github/pat')).toBe(true);

    view.unmount();
    accounts = { github: { connected: true, login: 'mona', method: 'app' } };
    wrap(<SettingsDrawer onClose={() => {}} />);
    expect(await screen.findByText('mona')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Sign out of GitHub' }));
    expect(calls.some((c) => c.method === 'DELETE' && c.url === '/api/accounts/github')).toBe(true);
  });

  it('asks for a new sign-in when GitHub rejected the token', async () => {
    accounts = { github: { connected: false, login: 'mona', method: 'app' } };
    wrap(<SettingsDrawer onClose={() => {}} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('no longer accepts');
  });
});

describe('Add from GitHub', () => {
  it('lists repositories and clones one with live progress', async () => {
    const user = userEvent.setup();
    wrap(<AddFromGitHub onClose={() => {}} onOpenSettings={() => {}} />);
    const list = await screen.findByRole('list', { name: 'Repositories' });
    expect(within(list).getByText('o/illusion')).toBeInTheDocument();
    expect(within(list).getByText(/private/)).toBeInTheDocument();
    await user.click(within(list).getByRole('button', { name: 'Clone room' }));
    const post = calls.find((c) => c.url === '/api/clone');
    expect(JSON.parse(post!.body!)).toEqual({ owner: 'o', repo: 'room' });
    expect(within(list).getByRole('button', { name: 'Clone illusion' })).toBeDisabled();
  });

  it('searches on the server once typing pauses', async () => {
    const user = userEvent.setup();
    wrap(<AddFromGitHub onClose={() => {}} onOpenSettings={() => {}} />);
    await screen.findByRole('list', { name: 'Repositories' });
    await user.type(screen.getByLabelText('Search repositories'), 'roo');
    await vi.waitFor(() =>
      expect(calls.some((c) => c.url === '/api/github/repos?q=roo')).toBe(true),
    );
    expect(calls.filter((c) => c.url.startsWith('/api/github/repos?q=r')).length).toBe(1);
  });

  it('sends the person to Settings when not signed in', async () => {
    repos = { status: 409, code: 'not_connected', detail: 'sign in to GitHub first' };
    const open = vi.fn();
    const user = userEvent.setup();
    wrap(<AddFromGitHub onClose={() => {}} onOpenSettings={open} />);
    await user.click(await screen.findByRole('button', { name: 'Open Settings' }));
    expect(open).toHaveBeenCalled();
  });
});

describe('GitHub sign-in finish', () => {
  it('reads and clears the code from the address bar', () => {
    history.replaceState(null, '', '/oauth/finish/?code=c1&state=s1');
    expect(takeOAuthFinish()).toEqual({ code: 'c1', state: 's1', error: undefined });
    expect(window.location.pathname + window.location.search).toBe('/');
    expect(takeOAuthFinish()).toBeNull();
  });

  it('posts the code with the session and reports the result', async () => {
    const done = vi.fn();
    wrap(<OAuthFinish params={{ code: 'c1', state: 's1' }} onDone={done} />);
    await vi.waitFor(() => expect(done).toHaveBeenCalledWith('Signed in to GitHub.', false));
    const post = calls.find((c) => c.url === '/api/oauth/complete');
    expect(JSON.parse(post!.body!)).toEqual({ code: 'c1', state: 's1' });
  });

  it('spends the state of a cancelled sign-in and says so', async () => {
    const done = vi.fn();
    wrap(<OAuthFinish params={{ state: 's1', error: 'access_denied' }} onDone={done} />);
    await vi.waitFor(() =>
      expect(done).toHaveBeenCalledWith('GitHub sign-in was cancelled.', true),
    );
    expect(JSON.parse(calls.find((c) => c.url === '/api/oauth/complete')!.body!)).toEqual({
      state: 's1',
      error: 'access_denied',
    });
  });

  it('explains an expired state and a callback without one', async () => {
    completeStatus = 400;
    const done = vi.fn();
    wrap(<OAuthFinish params={{ code: 'c', state: 's' }} onDone={done} />);
    await vi.waitFor(() => expect(done.mock.calls[0]?.[0]).toMatch(/expired or was already used/));
    const done2 = vi.fn();
    await act(async () => {
      wrap(<OAuthFinish params={{ error: 'not_configured' }} onDone={done2} />);
    });
    expect(done2).toHaveBeenCalledWith(expect.stringMatching(/Set up the GitHub App/), true);
  });
});
