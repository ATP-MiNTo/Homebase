import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeQueryClient } from '../api/hooks';
import type { App, AppList } from '../api/types';
import { Home } from './Home';

class FakeEventSource {
  static readonly CLOSED = 2;
  readyState = 0;
  addEventListener() {}
  close() {}
  set onerror(_: unknown) {}
  set onopen(_: unknown) {}
}

const fp = 'a'.repeat(64);
const base: App = { folder: 'x', state: 'stopped', offerLastGood: false };
const list: AppList = {
  version: 3,
  appsDir: '/home/me/HomeBase/apps',
  apps: [
    {
      ...base,
      folder: 'illusion',
      id: 'illusion',
      name: 'Illusion',
      state: 'needs_approval',
      fingerprint: fp,
      branch: 'main',
      origin: 'https://github.com/o/illusion.git',
      command: ['pnpm', 'dev', 'two words'],
      address: 'http://illusion.localhost:4300',
    },
    { ...base, folder: 'room', id: 'room', name: 'Room', state: 'stopped', branch: 'main' },
    {
      ...base,
      folder: 'broken',
      state: 'invalid',
      manifestError: { field: 'port', code: 'manifest_bad_port', message: 'must be 1024 to 65535' },
    },
    { ...base, folder: 'notes', state: 'not_set_up' },
  ],
};

const original = list.apps[0]!;

let orphans: { runId: number; folder: string; pid: number; startedAt: string; mode?: string }[] =
  [];
let calls: { method: string; url: string; body?: string }[] = [];

beforeEach(() => {
  calls = [];
  orphans = [];
  vi.stubGlobal('EventSource', FakeEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url, body: init?.body as string | undefined });
      if (url === '/api/orphans')
        return new Response(JSON.stringify({ orphans: orphans }), { status: 200 });
      if (url === '/api/apps')
        return new Response(JSON.stringify(list), { status: 200, headers: { ETag: '"v3"' } });
      return new Response(null, { status: 204 });
    }),
  );
});

afterEach(() => {
  list.apps[0] = original;
  vi.unstubAllGlobals();
});

function renderHome(props: { openNotifications?: boolean } = {}) {
  return render(
    <QueryClientProvider client={makeQueryClient()}>
      <Home version="0.2.0" {...props} />
    </QueryClientProvider>,
  );
}

describe('Home', () => {
  it('opens the Notifications drawer on arrival when the launch link asked for it', async () => {
    renderHome({ openNotifications: true });
    expect(await screen.findByRole('dialog', { name: 'Notifications' })).toBeInTheDocument();
  });

  it('keeps the Notifications drawer closed otherwise', async () => {
    renderHome();
    await screen.findByRole('region', { name: 'Apps' });
    expect(screen.queryByRole('dialog', { name: 'Notifications' })).toBeNull();
  });

  it('puts apps in their sections with their status', async () => {
    renderHome();
    const review = await screen.findByRole('region', { name: 'New, review before running' });
    expect(within(review).getByText('Illusion')).toBeInTheDocument();
    expect(within(review).getByText('Needs review')).toBeInTheDocument();
    const apps = screen.getByRole('region', { name: 'Apps' });
    expect(within(apps).getByText('Room')).toBeInTheDocument();
    expect(
      within(apps).getByText('homebase.json: port: must be 1024 to 65535'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByRole('region', { name: 'Not set up' })).getByText('notes'),
    ).toBeInTheDocument();
  });

  it('shows the exact command and approves the fingerprint that was shown', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    const dialog = screen.getByRole('dialog', { name: 'Run Illusion?' });
    for (const arg of ['pnpm', 'dev', 'two words'])
      expect(within(dialog).getByText(arg)).toBeInTheDocument();
    expect(within(dialog).getByText('https://github.com/o/illusion.git')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    await user.click(within(dialog).getByRole('button', { name: 'Approve' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post?.url).toBe('/api/apps/illusion/approve');
    expect(JSON.parse(post?.body ?? '{}')).toEqual({ fingerprint: fp });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('shows the installed program an app with a desktop build would run', async () => {
    const user = userEvent.setup();
    list.apps[0] = { ...original, desktop: '%LOCALAPPDATA%\\Programs\\Illusion\\illusion.exe' };
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    const dialog = screen.getByRole('dialog', { name: 'Run Illusion?' });
    expect(within(dialog).getByText(/Runs the installed program at/)).toHaveTextContent(
      'Runs the installed program at %LOCALAPPDATA%\\Programs\\Illusion\\illusion.exe',
    );
  });

  it('shows no installed program line for an app without a desktop build', async () => {
    const user = userEvent.setup();
    list.apps[0] = original;
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    expect(screen.queryByText(/Runs the installed program/)).toBeNull();
  });

  it('shows who may notify an app that receives messages', async () => {
    const user = userEvent.setup();
    list.apps[0] = {
      ...original,
      notifications: {
        accepts: ['task.done', 'alert'],
        webhook: '/homebase/notify',
        from: ['prdashboards', 'room'],
      },
    };
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    const dialog = screen.getByRole('dialog', { name: 'Run Illusion?' });
    expect(within(dialog).getByText('Can be notified by')).toBeInTheDocument();
    expect(within(dialog).getByText('prdashboards, room')).toBeInTheDocument();
    expect(within(dialog).getByText('task.done, alert')).toBeInTheDocument();
    expect(within(dialog).getByText('/homebase/notify')).toBeInTheDocument();
  });

  it('says when any app may notify it', async () => {
    const user = userEvent.setup();
    list.apps[0] = {
      ...original,
      notifications: { accepts: ['alert'], webhook: '/n', from: ['*'] },
    };
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    expect(screen.getByText('Any app on this computer')).toBeInTheDocument();
  });

  it('shows nothing about notifications for an app that does not receive', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    expect(screen.queryByText('Can be notified by')).not.toBeInTheDocument();
  });

  it('opens the notifications drawer from the toolbar', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Notifications' }));
    expect(screen.getByRole('dialog', { name: 'Notifications' })).toBeInTheDocument();
  });

  it('cancels the approval dialog with Escape', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Review' }));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('names a leftover desktop app as one', async () => {
    orphans = [
      { runId: 1, folder: 'illusion', pid: 10, startedAt: '2026-12-17T09:00:00Z', mode: 'desktop' },
      { runId: 2, folder: 'room', pid: 11, startedAt: '2026-12-17T09:00:00Z', mode: 'source' },
      { runId: 3, folder: 'old', pid: 12, startedAt: '2026-12-17T09:00:00Z' },
    ];
    renderHome();
    expect(await screen.findByText(/are still running/)).toHaveTextContent(
      'illusion (desktop app), room, old.',
    );
  });
});
