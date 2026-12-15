import { QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, within } from '@testing-library/react';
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

const base: App = { folder: 'x', state: 'stopped', offerLastGood: false };
let list: AppList;
let calls: { method: string; url: string }[] = [];

beforeEach(() => {
  calls = [];
  list = {
    version: 1,
    appsDir: '/apps',
    apps: [
      {
        ...base,
        folder: 'web',
        id: 'web',
        name: 'Web',
        state: 'running',
        address: 'http://web.localhost:4300',
      },
      { ...base, folder: 'api', id: 'api', name: 'Api', state: 'stopped' },
      {
        ...base,
        folder: 'dash',
        id: 'dash',
        name: 'Dash',
        state: 'running',
        address: 'http://127.0.0.1:4317',
        opensWithSignIn: true,
      },
      {
        ...base,
        folder: 'dashstop',
        id: 'dashstop',
        name: 'Dashstop',
        state: 'stopped',
        opensWithSignIn: true,
        offerLastGood: true,
      },
      {
        ...base,
        folder: 'bad',
        id: 'bad',
        name: 'Bad',
        state: 'failed',
        message: 'The app ended before it was ready: the app exited with code 3.',
        lastLines: ['boom'],
      },
    ],
  };
  vi.stubGlobal('EventSource', FakeEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ method: init?.method ?? 'GET', url });
      if (url === '/api/apps') return new Response(JSON.stringify(list), { status: 200 });
      if (url === '/api/orphans')
        return new Response(
          JSON.stringify({
            orphans: [{ runId: 1, folder: 'old', pid: 5, startedAt: '2026-12-06T00:00:00Z' }],
          }),
          { status: 200 },
        );
      if (url.endsWith('/runs')) return new Response(JSON.stringify({ runs: [] }), { status: 200 });
      return new Response(null, {
        status: init?.method === 'POST' && url.includes('/apps/') ? 202 : 204,
      });
    }),
  );
});

afterEach(() => vi.unstubAllGlobals());

function renderHome() {
  return render(
    <QueryClientProvider client={makeQueryClient()}>
      <Home version="0.3.0" />
    </QueryClientProvider>,
  );
}

describe('running apps', () => {
  it('shows the actions of each state and the reason of a failure', async () => {
    renderHome();
    const web = (await screen.findByText('Web')).closest('article')!;
    expect(within(web).getByRole('link', { name: 'Open' })).toHaveAttribute(
      'href',
      'http://web.localhost:4300',
    );
    expect(within(web).getByRole('button', { name: 'Stop' })).toBeInTheDocument();
    expect(within(web).getByRole('button', { name: 'Restart' })).toBeInTheDocument();
    const api = screen.getByText('Api').closest('article')!;
    expect(within(api).getByRole('button', { name: 'Start' })).toBeInTheDocument();
    const bad = screen.getByText('Bad').closest('article')!;
    expect(within(bad).getByText(/exited with code 3/)).toBeInTheDocument();
    expect(within(bad).getByLabelText('Last lines of Bad')).toHaveTextContent('boom');
  });

  it('opens a tab inside the click and points it at the app after the start is accepted', async () => {
    const tab = { opener: {}, location: { href: '' }, close: vi.fn() };
    const open = vi.fn(() => tab);
    vi.stubGlobal('open', open);
    const user = userEvent.setup();
    renderHome();
    const api = (await screen.findByText('Api')).closest('article')!;
    await user.click(within(api).getByRole('button', { name: 'Start' }));
    expect(open).toHaveBeenCalledWith('', '_blank');
    expect(tab.opener).toBeNull();
    await vi.waitFor(() => expect(tab.location.href).toBe('http://api.localhost:4300'));
    expect(calls.some((c) => c.method === 'POST' && c.url === '/api/apps/api/start')).toBe(true);
  });

  it('opens an app with its own sign-in through the HomeBase open route', async () => {
    renderHome();
    const dash = (await screen.findByText('Dash')).closest('article')!;
    const link = within(dash).getByRole('link', { name: 'Open' });
    expect(link).toHaveAttribute('href', '/api/apps/dash/open');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    const web = screen.getByText('Web').closest('article')!;
    expect(within(web).getByRole('link', { name: 'Open' })).toHaveAttribute(
      'href',
      'http://web.localhost:4300',
    );
  });

  it('points the tab opened by Start at the open route for an app with its own sign-in', async () => {
    const tab = { opener: {}, location: { href: '' }, close: vi.fn() };
    vi.stubGlobal(
      'open',
      vi.fn(() => tab),
    );
    const user = userEvent.setup();
    renderHome();
    const card = (await screen.findByText('Dashstop')).closest('article')!;
    await user.click(within(card).getByRole('button', { name: 'Start' }));
    await vi.waitFor(() => expect(tab.location.href).toBe('/api/apps/dashstop/open'));
    tab.location.href = '';
    await user.click(within(card).getByRole('button', { name: 'Run last working version' }));
    await vi.waitFor(() => expect(tab.location.href).toBe('/api/apps/dashstop/open'));
    expect(calls.some((c) => c.url === '/api/apps/dashstop/start-last-good')).toBe(true);
  });

  it('runs the last working version after a failed update and shows the update outcome', async () => {
    list.apps[list.apps.findIndex((a) => a.id === 'bad')] = {
      ...list.apps.find((a) => a.id === 'bad')!,
      offerLastGood: true,
      update: 'fast_forward',
    };
    const tab = { opener: {}, location: { href: '' }, close: vi.fn() };
    vi.stubGlobal(
      'open',
      vi.fn(() => tab),
    );
    const user = userEvent.setup();
    renderHome();
    const bad = (await screen.findByText('Bad')).closest('article')!;
    expect(within(bad).getByText('Updated')).toBeInTheDocument();
    expect(
      within(screen.getByText('Api').closest('article')!).queryByRole('button', {
        name: 'Run last working version',
      }),
    ).toBeNull();
    await user.click(within(bad).getByRole('button', { name: 'Run last working version' }));
    await vi.waitFor(() => expect(tab.location.href).toBe('http://bad.localhost:4300'));
    expect(
      calls.some((c) => c.method === 'POST' && c.url === '/api/apps/bad/start-last-good'),
    ).toBe(true);
  });

  it('opens no tab for an app that starts as a desktop run', async () => {
    const open = vi.fn();
    vi.stubGlobal('open', open);
    list.apps.push({
      ...base,
      folder: 'desk',
      id: 'desk',
      name: 'Desk',
      desktop: '%LOCALAPPDATA%\\Programs\\Desk\\desk.exe',
      desktopAvailable: true,
    });
    const user = userEvent.setup();
    renderHome();
    const desk = (await screen.findByText('Desk')).closest('article')!;
    await user.click(within(desk).getByRole('button', { name: 'Start' }));
    await vi.waitFor(() =>
      expect(calls.some((c) => c.method === 'POST' && c.url === '/api/apps/desk/start')).toBe(true),
    );
    expect(open).not.toHaveBeenCalled();
  });

  it('still opens a tab when the desktop build is not installed, and for the last working version', async () => {
    const tab = { opener: {}, location: { href: '' }, close: vi.fn() };
    const open = vi.fn(() => tab);
    vi.stubGlobal('open', open);
    list.apps.push(
      {
        ...base,
        folder: 'nodesk',
        id: 'nodesk',
        name: 'Nodesk',
        desktop: '%LOCALAPPDATA%\\Programs\\Desk\\desk.exe',
        desktopAvailable: false,
      },
      {
        ...base,
        folder: 'deskgood',
        id: 'deskgood',
        name: 'Deskgood',
        desktop: '/Applications/Desk.app/Contents/MacOS/desk',
        desktopAvailable: true,
        offerLastGood: true,
      },
    );
    const user = userEvent.setup();
    renderHome();
    const nodesk = (await screen.findByText('Nodesk')).closest('article')!;
    await user.click(within(nodesk).getByRole('button', { name: 'Start' }));
    await vi.waitFor(() => expect(tab.location.href).toBe('http://nodesk.localhost:4300'));
    tab.location.href = '';
    const good = screen.getByText('Deskgood').closest('article')!;
    await user.click(within(good).getByRole('button', { name: 'Run last working version' }));
    await vi.waitFor(() => expect(tab.location.href).toBe('http://deskgood.localhost:4300'));
    expect(open).toHaveBeenCalledTimes(2);
  });

  it('says a running desktop app has its own window and keeps Open', async () => {
    list.apps.push({
      ...base,
      folder: 'desk',
      id: 'desk',
      name: 'Desk',
      state: 'running',
      address: 'http://desk.localhost:4300',
      runMode: 'desktop',
      desktopAvailable: true,
      update: 'desktop_app',
    });
    renderHome();
    const desk = (await screen.findByText('Desk')).closest('article')!;
    expect(within(desk).getByText('Running in its own window')).toBeInTheDocument();
    expect(within(desk).getByText('Desktop app, updates itself')).toBeInTheDocument();
    expect(within(desk).getByRole('link', { name: 'Open' })).toHaveAttribute(
      'href',
      'http://desk.localhost:4300',
    );
    const web = screen.getByText('Web').closest('article')!;
    expect(within(web).queryByText('Running in its own window')).toBeNull();
  });

  it('offers to stop leftover apps', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Stop leftover apps' }));
    expect(calls.some((c) => c.method === 'POST' && c.url === '/api/orphans/stop')).toBe(true);
  });
});

describe('quit dialog', () => {
  it('lists running apps, starts on Quit, and Enter quits', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Quit' }));
    const dialog = screen.getByRole('dialog', { name: 'Quit HomeBase?' });
    expect(within(dialog).getByText('Web')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Quit' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText(/stopped every app and quit/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === 'POST' && c.url === '/api/quit')).toBe(true);
  });

  it('cancels with Escape and returns focus to the Quit button', async () => {
    const user = userEvent.setup();
    renderHome();
    const quit = await screen.findByRole('button', { name: 'Quit' });
    await user.click(quit);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(quit).toHaveFocus();
    expect(calls.some((c) => c.url === '/api/quit')).toBe(false);
  });

  it('cancels with a click on the backdrop', async () => {
    const user = userEvent.setup();
    renderHome();
    await user.click(await screen.findByRole('button', { name: 'Quit' }));
    fireEvent.mouseDown(screen.getByTestId('dialog-backdrop'));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(calls.some((c) => c.url === '/api/quit')).toBe(false);
  });
});

describe('details drawer', () => {
  it('shows the command and loads the runs once', async () => {
    const user = userEvent.setup();
    list.apps[1] = { ...list.apps[1]!, command: ['pnpm', 'start'] };
    renderHome();
    const api = (await screen.findByText('Api')).closest('article')!;
    await user.click(within(api).getByRole('button', { name: 'Details' }));
    const drawer = screen.getByRole('dialog', { name: 'Api' });
    expect(within(drawer).getByText('pnpm start')).toBeInTheDocument();
    expect(await within(drawer).findByText('No runs yet.')).toBeInTheDocument();
    expect(calls.filter((c) => c.url === '/api/apps/api/runs')).toHaveLength(1);
  });
});
