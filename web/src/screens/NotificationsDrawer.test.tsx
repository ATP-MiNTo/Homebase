import { QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EventStream } from '../api/events';
import { makeQueryClient, useLiveEvents } from '../api/hooks';
import type { Notification } from '../api/types';
import { NotificationsDrawer } from './NotificationsDrawer';

class FakeEventSource {
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  readyState = 1;
  listeners = new Map<string, (ev: MessageEvent<string>) => void>();
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor() {
    FakeEventSource.all.push(this);
  }
  addEventListener(name: string, fn: (ev: MessageEvent<string>) => void) {
    this.listeners.set(name, fn);
  }
  close() {}
  emit(name: string, data: unknown) {
    this.listeners.get(name)?.({ data: JSON.stringify(data) } as MessageEvent<string>);
  }
}

const rows: Notification[] = [
  {
    id: 'm2',
    from: 'prdashboards',
    to: 'illusion',
    type: 'task.done',
    title: 'Build finished',
    status: 'delivered',
    attempts: 1,
    createdAt: '2026-12-08T10:00:00Z',
    deliveredAt: '2026-12-08T10:00:01Z',
  },
  {
    id: 'm1',
    from: 'prdashboards',
    to: 'room',
    type: 'alert',
    title: '<b>Disk full</b>',
    status: 'queued',
    attempts: 4,
    lastError: 'HTTP 500',
    createdAt: '2026-12-08T09:00:00Z',
  },
  {
    id: 'm0',
    from: 'a',
    to: 'b',
    type: 'alert',
    title: 'Waiting',
    status: 'queued',
    attempts: 0,
    createdAt: '2026-12-08T08:00:00Z',
  },
];

let urls: string[] = [];
let posts: string[] = [];
let body: Notification[] = rows;

function Live({ children }: { children: React.ReactNode }) {
  useLiveEvents([]);
  return children;
}

beforeEach(() => {
  urls = [];
  posts = [];
  body = rows;
  FakeEventSource.all = [];
  vi.stubGlobal('EventSource', FakeEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'POST') {
        posts.push(url);
        return new Response(null, { status: 204 });
      }
      urls.push(url);
      return new Response(JSON.stringify({ notifications: body }), { status: 200 });
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

function renderDrawer() {
  return render(
    <QueryClientProvider client={makeQueryClient()}>
      <Live>
        <NotificationsDrawer onClose={() => {}} />
      </Live>
    </QueryClientProvider>,
  );
}

describe('NotificationsDrawer', () => {
  it('lists the messages with their delivery state, as text', async () => {
    renderDrawer();
    const list = await screen.findByRole('list', { name: 'Messages' });
    const items = within(list).getAllByRole('listitem');
    expect(items).toHaveLength(3);
    expect(within(items[0]!).getByText('Build finished')).toBeInTheDocument();
    expect(within(items[0]!).getByText('Delivered')).toBeInTheDocument();
    expect(
      within(items[0]!).getByText(/prdashboards to illusion · task\.done/),
    ).toBeInTheDocument();
    expect(within(items[1]!).getByText('Waiting in inbox')).toBeInTheDocument();
    expect(within(items[1]!).getByText(/4 tries · last error: HTTP 500/)).toBeInTheDocument();
    // A title is text, never markup.
    expect(within(items[1]!).getByText('<b>Disk full</b>')).toBeInTheDocument();
    expect(within(items[2]!).getByText('Queued')).toBeInTheDocument();
    expect(urls).toEqual(['/api/notifications?limit=100']);
  });

  it('tells HomeBase once that the notifications were seen', async () => {
    const view = renderDrawer();
    await screen.findByRole('list', { name: 'Messages' });
    expect(posts).toEqual(['/api/notifications/seen']);
    view.rerender(
      <QueryClientProvider client={makeQueryClient()}>
        <Live>
          <NotificationsDrawer onClose={() => {}} />
        </Live>
      </QueryClientProvider>,
    );
    expect(posts).toHaveLength(1);
  });

  it('says so when there are no messages', async () => {
    body = [];
    renderDrawer();
    expect(await screen.findByText(/No messages yet/)).toBeInTheDocument();
  });

  it('refetches on a notification event, without polling', async () => {
    renderDrawer();
    await screen.findByRole('list', { name: 'Messages' });
    expect(urls).toHaveLength(1);
    body = [{ ...rows[0]!, id: 'm3', title: 'Newest' }, ...rows];
    await act(async () => {
      FakeEventSource.all[0]!.emit('notification', { count: 1 });
    });
    expect(await screen.findByText('Newest')).toBeInTheDocument();
    expect(urls).toHaveLength(2);
  });

  it('shows a failure to load', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(JSON.stringify({ code: 'x', title: 'boom', status: 500 }), { status: 500 }),
      ),
    );
    renderDrawer();
    expect(await screen.findByRole('alert')).toBeInTheDocument();
  });
});

describe('EventStream', () => {
  it('routes notification events to their handler', () => {
    const notification = vi.fn();
    const noop = () => {};
    const s = new EventStream({
      apps: noop,
      appStatus: noop,
      log: noop,
      clone: noop,
      notification,
      reconnected: noop,
    });
    s.start();
    FakeEventSource.all[0]!.emit('notification', { count: 2 });
    expect(notification).toHaveBeenCalledWith({ count: 2 });
  });
});
