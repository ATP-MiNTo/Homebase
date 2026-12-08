import type { AppStatusEvent, AppsEvent, CloneEvent, LogEvent, NotificationEvent } from './types';

export interface EventHandlers {
  apps: (e: AppsEvent) => void;
  appStatus: (e: AppStatusEvent) => void;
  log: (e: LogEvent) => void;
  clone: (e: CloneEvent) => void;
  notification: (e: NotificationEvent) => void;
  reconnected: () => void;
}

/**
 * One SSE connection for the page. The log streams it carries are chosen with ?logs=, so the
 * connection is reopened only when the set of open log panels changes.
 */
export class EventStream {
  private source: EventSource | null = null;
  private logs: string[] = [];
  private retry = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private opened = false;
  private closed = false;

  constructor(private readonly handlers: EventHandlers) {}

  start(): void {
    this.connect();
  }

  setLogs(ids: string[]): void {
    const next = [...new Set(ids)].sort();
    if (next.join(',') === this.logs.join(',')) return;
    this.logs = next;
    if (this.source) {
      this.connect();
    }
  }

  stop(): void {
    this.closed = true;
    clearTimeout(this.timer);
    this.source?.close();
    this.source = null;
  }

  private connect(): void {
    this.source?.close();
    const url = this.logs.length
      ? `/events?logs=${encodeURIComponent(this.logs.join(','))}`
      : '/events';
    const source = new EventSource(url);
    this.source = source;
    const parse =
      <T>(fn: (v: T) => void) =>
      (ev: MessageEvent<string>) =>
        fn(JSON.parse(ev.data) as T);
    source.addEventListener('apps', parse(this.handlers.apps));
    source.addEventListener('app-status', parse(this.handlers.appStatus));
    source.addEventListener('log', parse(this.handlers.log));
    source.addEventListener('clone', parse(this.handlers.clone));
    source.addEventListener('notification', parse(this.handlers.notification));
    source.onopen = () => {
      // Any open after the first, including a switch of log streams, may have missed events.
      if (this.opened) this.handlers.reconnected();
      this.opened = true;
      this.retry = 0;
    };
    source.onerror = () => {
      if (source.readyState !== EventSource.CLOSED || this.closed) return;
      // The browser gave up (for example HomeBase restarted): reconnect with backoff.
      const delay = Math.min(30_000, 500 * 2 ** this.retry);
      this.retry += 1;
      this.timer = setTimeout(() => this.connect(), delay);
    };
  }
}
