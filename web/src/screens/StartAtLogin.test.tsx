import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeQueryClient } from '../api/hooks';
import type { LoginItem } from '../api/types';
import { SettingsDrawer } from './SettingsDrawer';

let item: LoginItem;
let putStatus = 200;
let calls: { method: string; url: string; body?: string }[] = [];

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });

beforeEach(() => {
  calls = [];
  putStatus = 200;
  item = { supported: true, enabled: false, current: false };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ method, url, body: init?.body as string | undefined });
      if (url === '/api/settings')
        return json({ appsDir: '/apps', loginItem: item, notifyWindowMinutes: 30 });
      if (url === '/api/settings/start-at-login') {
        if (putStatus !== 200)
          return json({ code: 'login_item_failed', status: 500, title: 'x', detail: 'No.' }, 500);
        const enabled = (JSON.parse(init!.body as string) as { enabled: boolean }).enabled;
        return json({ supported: true, enabled, current: enabled });
      }
      if (url === '/api/setup') return json({ configured: false, callbackUrl: 'http://x/cb' });
      if (url === '/api/accounts') return json({ github: { connected: false } });
      return new Response(null, { status: 204 });
    }),
  );
});

afterEach(() => vi.unstubAllGlobals());

function open() {
  render(
    <QueryClientProvider client={makeQueryClient()}>
      <SettingsDrawer onClose={() => {}} />
    </QueryClientProvider>,
  );
}

const label = 'Start HomeBase when I sign in';

describe('Start at login', () => {
  it('is hidden when the system has no login items', async () => {
    item = { supported: false, enabled: false, current: false };
    open();
    await screen.findByLabelText('Apps folder');
    expect(screen.queryByLabelText(label)).toBeNull();
  });

  it('shows an unchecked box with its hint, and turns on and off', async () => {
    const user = userEvent.setup();
    open();
    const box = await screen.findByRole('checkbox', { name: label });
    expect(box).not.toBeChecked();
    expect(box).toHaveAccessibleDescription(
      'HomeBase starts in the tray, without opening the browser.',
    );
    await user.click(box);
    expect(await screen.findByRole('checkbox', { name: label, checked: true })).toBeInTheDocument();
    expect(calls.find((c) => c.url === '/api/settings/start-at-login')).toMatchObject({
      method: 'PUT',
      body: JSON.stringify({ enabled: true }),
    });
    await user.click(screen.getByRole('checkbox', { name: label }));
    expect(
      await screen.findByRole('checkbox', { name: label, checked: false }),
    ).toBeInTheDocument();
    expect(calls.filter((c) => c.url === '/api/settings/start-at-login')).toHaveLength(2);
    expect(calls.filter((c) => c.url === '/api/settings')).toHaveLength(1);
  });

  it('says so when HomeBase moved since it was turned on', async () => {
    item = { supported: true, enabled: true, current: false };
    open();
    expect(await screen.findByRole('checkbox', { name: label, checked: true })).toBeInTheDocument();
    expect(
      screen.getByText(
        'HomeBase moved since this was turned on. Turn it off and on again to update it.',
      ),
    ).toBeInTheDocument();
  });

  it('shows no warning when the item is current', async () => {
    item = { supported: true, enabled: true, current: true };
    open();
    expect(await screen.findByRole('checkbox', { name: label, checked: true })).toBeInTheDocument();
    expect(screen.queryByText(/HomeBase moved/)).toBeNull();
  });

  it('shows the server message and keeps the box as it was when the change fails', async () => {
    putStatus = 500;
    const user = userEvent.setup();
    open();
    await user.click(await screen.findByRole('checkbox', { name: label }));
    expect(await screen.findByRole('alert')).toHaveTextContent('No.');
    expect(screen.getByRole('checkbox', { name: label })).not.toBeChecked();
  });
});
