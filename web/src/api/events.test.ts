import { QueryClientProvider } from '@tanstack/react-query';
import { renderHook } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EventStream } from './events';
import { keys, makeQueryClient, useLiveEvents } from './hooks';

class FakeEventSource {
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  readyState = 1;
  listeners = new Map<string, (ev: MessageEvent<string>) => void>();
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(readonly url: string) {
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

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal('EventSource', FakeEventSource);
});
afterEach(() => vi.unstubAllGlobals());

describe('EventStream', () => {
  it('reports a reopen after switching log streams as well as after a drop', () => {
    const reconnected = vi.fn();
    const noop = () => {};
    const s = new EventStream({
      apps: noop,
      appStatus: noop,
      log: noop,
      clone: noop,
      notification: noop,
      reconnected,
    });
    s.start();
    FakeEventSource.all[0]!.onopen?.();
    expect(reconnected).not.toHaveBeenCalled();
    s.setLogs(['a']);
    expect(FakeEventSource.all[1]!.url).toBe('/events?logs=a');
    FakeEventSource.all[1]!.onopen?.();
    expect(reconnected).toHaveBeenCalledTimes(1);
  });
});

describe('app-status events', () => {
  it('refreshes the run list only when a run begins, becomes ready or ends', () => {
    const qc = makeQueryClient();
    qc.setQueryData(keys.apps, { version: 1, appsDir: '/a', apps: [] });
    const spy = vi.spyOn(qc, 'invalidateQueries');
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(QueryClientProvider, { client: qc }, children);
    renderHook(() => useLiveEvents([]), { wrapper });
    const es = FakeEventSource.all[0]!;
    let version = 1;
    const send = (state: string) => {
      version += 1;
      es.emit('app-status', { version, app: { folder: 'x', id: 'x', state } });
    };
    const runCalls = () =>
      spy.mock.calls.filter((c) => JSON.stringify(c[0]?.queryKey) === '["runs","x"]').length;
    for (const state of ['updating', 'stopping', 'needs_approval']) send(state);
    expect(runCalls()).toBe(0);
    for (const state of ['building', 'running', 'stopped', 'failed']) send(state);
    expect(runCalls()).toBe(4);
  });
});
