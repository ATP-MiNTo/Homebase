import { QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeQueryClient } from '../api/hooks';
import { SettingsDrawer } from './SettingsDrawer';

let minutes = 30;
let putStatus = 200;
let puts: string[] = [];

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });

beforeEach(() => {
  minutes = 30;
  putStatus = 200;
  puts = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/settings')
        return json({
          appsDir: '/apps',
          loginItem: { supported: false, enabled: false, current: false },
          notifyWindowMinutes: minutes,
        });
      if (url === '/api/settings/notify-window') {
        puts.push(init?.body as string);
        if (putStatus !== 200)
          return json(
            { code: 'invalid_setting', status: 400, title: 'x', detail: 'Not allowed.' },
            400,
          );
        return json(JSON.parse(init!.body as string));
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

const label = 'Show the tray dot for new notifications for';

describe('Notification window', () => {
  it('shows the saved window with its hint', async () => {
    minutes = 90;
    open();
    const slider = await screen.findByRole('slider', { name: label });
    expect(slider).toHaveAttribute('aria-valuetext', '1 hour 30 minutes');
    expect(slider).toHaveAccessibleDescription('Opening Notifications clears the dot.');
  });

  it('saves the stop that was chosen, once, on release', async () => {
    open();
    const slider = await screen.findByRole('slider', { name: label });
    expect(slider).toHaveAttribute('aria-valuetext', '30 minutes');
    fireEvent.input(slider, { target: { value: '5' } });
    expect(slider).toHaveAttribute('aria-valuetext', '1 hour');
    expect(puts).toEqual([]);
    fireEvent.change(slider);
    await vi.waitFor(() => expect(puts).toEqual(['{"minutes":60}']));
    await vi.waitFor(() => expect(slider).toHaveAttribute('aria-valuetext', '1 hour'));
  });

  it('shows an error and goes back to the saved value when the save fails', async () => {
    putStatus = 400;
    open();
    const slider = await screen.findByRole('slider', { name: label });
    fireEvent.input(slider, { target: { value: '7' } });
    fireEvent.change(slider);
    expect(await screen.findByText('Not allowed.')).toBeInTheDocument();
    expect(screen.getByRole('slider', { name: label })).toHaveAttribute(
      'aria-valuetext',
      '30 minutes',
    );
  });

  it('goes back to the saved value after two failed saves in a row', async () => {
    putStatus = 400;
    open();
    let slider = await screen.findByRole('slider', { name: label });
    for (const value of ['7', '2']) {
      const before = puts.length;
      fireEvent.input(slider, { target: { value } });
      fireEvent.change(slider);
      await vi.waitFor(() => expect(puts.length).toBe(before + 1));
      await vi.waitFor(() =>
        expect(screen.getByRole('slider', { name: label })).toHaveAttribute(
          'aria-valuetext',
          '30 minutes',
        ),
      );
      slider = screen.getByRole('slider', { name: label });
    }
    expect(puts).toHaveLength(2);
  });
});
