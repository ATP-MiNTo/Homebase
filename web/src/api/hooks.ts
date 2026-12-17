import {
  QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
} from '@tanstack/react-query';
import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { etagCache, request } from './client';
import { EventStream } from './events';
import type {
  Accounts,
  App,
  AppList,
  CloneEvent,
  Notification,
  Orphan,
  Repo,
  Run,
  Settings,
  SettingsState,
  LoginItem,
  Setup,
  Tool,
} from './types';

export const keys = {
  apps: ['apps'] as const,
  logs: (id: string) => ['logs', id] as const,
  runs: (id: string) => ['runs', id] as const,
  orphans: ['orphans'] as const,
  tools: ['tools'] as const,
  settings: ['settings'] as const,
  setup: ['setup'] as const,
  accounts: ['accounts'] as const,
  notifications: ['notifications'] as const,
  repos: (q: string) => ['repos', q] as const,
};

export function makeQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      // Data changes are pushed over SSE, so nothing refetches on its own.
      queries: { staleTime: Infinity, refetchOnWindowFocus: false, retry: false },
      mutations: { retry: false },
    },
  });
}

const fetchApps = etagCache<AppList>('/api/apps');

export function useApps() {
  return useQuery({ queryKey: keys.apps, queryFn: fetchApps });
}

/* ---------- live events ---------- */

/** Clone progress is a small external store fed by SSE. */
const cloneState = {
  lines: [] as string[],
  done: false,
  error: '',
  folder: '',
  listeners: new Set<() => void>(),
  snapshot: { lines: [] as string[], done: false, error: '', folder: '' },
};

function emitClone() {
  cloneState.snapshot = {
    lines: cloneState.lines,
    done: cloneState.done,
    error: cloneState.error,
    folder: cloneState.folder,
  };
  cloneState.listeners.forEach((l) => l());
}

export function resetClone() {
  cloneState.lines = [];
  cloneState.done = false;
  cloneState.error = '';
  cloneState.folder = '';
  emitClone();
}

function onClone(e: CloneEvent) {
  if (e.line) cloneState.lines = [...cloneState.lines.slice(-200), e.line];
  if (e.done) cloneState.done = true;
  if (e.error) cloneState.error = e.error;
  if (e.folder) cloneState.folder = e.folder;
  emitClone();
}

export function useCloneProgress() {
  return useSyncExternalStore(
    (l) => {
      cloneState.listeners.add(l);
      return () => cloneState.listeners.delete(l);
    },
    () => cloneState.snapshot,
  );
}

// A run begins, becomes ready or ends in these states; other changes leave the run list alone.
const RUN_STATES = new Set<string>(['building', 'running', 'stopped', 'failed']);
const MAX_LOG_LINES = 5000;
let stream: EventStream | null = null;

/** Opens the page's one SSE connection and routes events into the query cache. */
export function useLiveEvents(openLogs: string[], enabled = true) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    const s = new EventStream({
      apps: (e) => {
        const cached = qc.getQueryData<AppList>(keys.apps);
        if (!cached || cached.version < e.version)
          void qc.invalidateQueries({ queryKey: keys.apps });
      },
      appStatus: (e) => {
        const cached = qc.getQueryData<AppList>(keys.apps);
        if (cached && cached.version + 1 === e.version) {
          qc.setQueryData<AppList>(keys.apps, {
            ...cached,
            version: e.version,
            apps: cached.apps.map((a) => (a.folder === e.app.folder ? e.app : a)),
          });
        } else if (!cached || cached.version < e.version) {
          void qc.invalidateQueries({ queryKey: keys.apps });
        }
        if (e.app.id && RUN_STATES.has(e.app.state))
          void qc.invalidateQueries({ queryKey: keys.runs(e.app.id), refetchType: 'active' });
      },
      log: (e) => {
        qc.setQueryData<string[]>(keys.logs(e.id), (prev) => {
          const base = e.reset || !prev ? [] : prev;
          const next = base.concat(e.lines);
          return next.length > MAX_LOG_LINES ? next.slice(-MAX_LOG_LINES) : next;
        });
      },
      clone: onClone,
      // Only an open Notifications drawer refetches; a closed one is refetched when it opens.
      notification: () => {
        void qc.invalidateQueries({ queryKey: keys.notifications, refetchType: 'active' });
      },
      reconnected: () => {
        void qc.invalidateQueries({ queryKey: keys.apps });
      },
    });
    stream = s;
    s.start();
    return () => {
      s.stop();
      stream = null;
    };
  }, [qc, enabled]);

  const joined = useMemo(() => [...openLogs].sort().join(','), [openLogs]);
  useEffect(() => {
    stream?.setLogs(joined ? joined.split(',') : []);
  }, [joined]);
}

/** Log lines arrive over SSE only (the stream starts with a snapshot), so this never fetches. */
export function useLogs(id: string) {
  return useQuery<string[]>({
    queryKey: keys.logs(id),
    queryFn: () => Promise.resolve([]),
    initialData: [],
  }).data;
}

/* ---------- reads ---------- */

export function useRuns(id: string) {
  return useQuery({
    queryKey: keys.runs(id),
    queryFn: async () => (await request<{ runs: Run[] }>('GET', `/api/apps/${id}/runs`)).runs,
  });
}

export function useOrphans() {
  return useQuery({
    queryKey: keys.orphans,
    queryFn: async () => (await request<{ orphans: Orphan[] }>('GET', '/api/orphans')).orphans,
  });
}

export function useTools(enabled: boolean) {
  return useQuery({
    queryKey: keys.tools,
    queryFn: async () => (await request<{ tools: Tool[] }>('GET', '/api/tools')).tools,
    enabled,
  });
}

export function useSettings() {
  return useQuery({
    queryKey: keys.settings,
    queryFn: () => request<SettingsState>('GET', '/api/settings'),
  });
}

export function useSetup() {
  return useQuery({ queryKey: keys.setup, queryFn: () => request<Setup>('GET', '/api/setup') });
}

export function useAccounts() {
  return useQuery({
    queryKey: keys.accounts,
    queryFn: () => request<Accounts>('GET', '/api/accounts'),
  });
}

/** The delivery log of the messages between apps, newest first. Changes arrive over SSE. */
export function useNotifications() {
  return useQuery({
    queryKey: keys.notifications,
    queryFn: async () =>
      (await request<{ notifications: Notification[] }>('GET', '/api/notifications?limit=100'))
        .notifications,
  });
}

export function useRepos(q: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.repos(q),
    queryFn: async () =>
      (await request<{ repos: Repo[] }>('GET', `/api/github/repos?q=${encodeURIComponent(q)}`))
        .repos,
    enabled,
    staleTime: 5 * 60_000,
  });
}

/* ---------- writes ---------- */

function useAction<V>(fn: (v: V) => Promise<unknown>, invalidate: (v: V) => QueryKey[] = () => []) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (_d, v) => {
      for (const key of invalidate(v)) void qc.invalidateQueries({ queryKey: key });
    },
  });
}

const appAction = (path: string) => (id: string) => request('POST', `/api/apps/${id}/${path}`);

// App state changes come back over SSE; no list refetch needed.
export const useStart = () => useAction(appAction('start'));
export const useStartLastGood = () => useAction(appAction('start-last-good'));
export const useStop = () => useAction(appAction('stop'));
export const useRestart = () => useAction(appAction('restart'));
export const useReveal = () => useAction(appAction('reveal'));

export const useApprove = () =>
  useAction((v: { id: string; fingerprint: string }) =>
    request('POST', `/api/apps/${v.id}/approve`, { fingerprint: v.fingerprint }),
  );
export const useForgetApproval = () =>
  useAction((id: string) => request('DELETE', `/api/apps/${id}/approval`));
export const useClearLogs = () => {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => request('DELETE', `/api/apps/${id}/logs`),
    onSuccess: (_d, id) => qc.setQueryData(keys.logs(id), []),
  });
};

export const useStopOrphans = () =>
  useAction(
    () => request('POST', '/api/orphans/stop'),
    () => [keys.orphans],
  );
export const useQuit = () => useAction(() => request('POST', '/api/quit'));
export const useRevokeAll = () => useAction(() => request('POST', '/api/sessions/revoke-all'));

export const useSaveSettings = () => {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (s: Settings) => request<Settings>('PUT', '/api/settings', s),
    onSuccess: (s) =>
      qc.setQueryData<SettingsState>(keys.settings, (old) => (old ? { ...old, ...s } : old)),
  });
};

export const useSetStartAtLogin = () => {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (enabled: boolean) =>
      request<LoginItem>('PUT', '/api/settings/start-at-login', { enabled }),
    onSuccess: (loginItem) =>
      qc.setQueryData<SettingsState>(keys.settings, (old) => (old ? { ...old, loginItem } : old)),
  });
};
export const useSetNotifyWindow = () => {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (minutes: number) =>
      request<{ minutes: number }>('PUT', '/api/settings/notify-window', { minutes }),
    onSuccess: ({ minutes }) =>
      qc.setQueryData<SettingsState>(keys.settings, (old) =>
        old ? { ...old, notifyWindowMinutes: minutes } : old,
      ),
  });
};

/** Tells HomeBase the owner has opened Notifications, which clears the tray's dot. */
export const useMarkNotificationsSeen = () =>
  useMutation({ mutationFn: () => request<void>('POST', '/api/notifications/seen') });

export const useSaveSetup = () =>
  useAction(
    (v: { clientId: string; clientSecret: string }) => request('PUT', '/api/setup/github', v),
    () => [keys.setup],
  );
export const useSavePAT = () =>
  useAction(
    (token: string) => request('PUT', '/api/github/pat', { token }),
    () => [keys.accounts],
  );
export const useSignOut = () =>
  useAction(
    () => request('DELETE', '/api/accounts/github'),
    () => [keys.accounts, ['repos']],
  );
export const useCompleteOAuth = () =>
  useAction(
    (v: { code?: string; state: string; error?: string }) =>
      request('POST', '/api/oauth/complete', v),
    () => [keys.accounts],
  );
export const useClone = () =>
  useAction((v: { owner: string; repo: string }) => {
    resetClone();
    return request('POST', '/api/clone', v);
  });

export async function refreshRepos(qc: QueryClient, q: string): Promise<void> {
  const repos = (
    await request<{ repos: Repo[] }>(
      'GET',
      `/api/github/repos?q=${encodeURIComponent(q)}&refresh=true`,
    )
  ).repos;
  qc.removeQueries({ queryKey: ['repos'] });
  qc.setQueryData(keys.repos(q), repos);
}

export type { App };
