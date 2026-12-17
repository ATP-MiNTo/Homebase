import { useMemo, useRef, useState } from 'react';
import {
  useApps,
  useLiveEvents,
  useOrphans,
  useQuit,
  useRestart,
  useStart,
  useStartLastGood,
  useStop,
  useStopOrphans,
} from '../api/hooks';
import type { App } from '../api/types';
import { Button, Notice, Page, Row, Section, Stack, Toolbar } from '../ui';
import { AddFromGitHub } from './AddFromGitHub';
import { AppCard, type AppActions } from './AppCard';
import { AppDrawer } from './AppDrawer';
import { ApprovalDialog } from './ApprovalDialog';
import {
  groupOf,
  isActive,
  openRoute,
  proxyAddress,
  startsAsDesktop,
  type Group,
} from './appStatus';
import { NotificationsDrawer } from './NotificationsDrawer';
import { QuitDialog } from './QuitDialog';
import { SettingsDrawer } from './SettingsDrawer';

export interface HomeProps {
  version: string;
  /** A sentence to show on arrival, such as the result of a GitHub sign-in. */
  notice?: string;
  noticeFailed?: boolean;
  /** Opens the Notifications drawer on arrival, as the tray's Notifications item asks. */
  openNotifications?: boolean;
}

/**
 * Opens a tab inside the click, so no popup blocker stops it, and points it at the app once the
 * start is accepted. The tab shows HomeBase's "Starting" page until the app is up.
 */
function pendingTab(): { go: (url: string) => void; close: () => void } {
  const tab = window.open('', '_blank');
  if (tab) tab.opener = null;
  return {
    go: (url) => {
      if (tab) tab.location.href = url;
    },
    close: () => tab?.close(),
  };
}

export function Home({ version, notice, noticeFailed, openNotifications }: HomeProps) {
  const apps = useApps();
  const orphans = useOrphans();
  const stopOrphans = useStopOrphans();
  const start = useStart();
  const startLastGood = useStartLastGood();
  const stop = useStop();
  const restart = useRestart();
  const quit = useQuit();
  const [reviewing, setReviewing] = useState<string | null>(null);
  const [detail, setDetail] = useState<string | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(Boolean(notice));
  const [addOpen, setAddOpen] = useState(false);
  const [notificationsOpen, setNotificationsOpen] = useState(Boolean(openNotifications));
  const [quitOpen, setQuitOpen] = useState(false);
  const quitButton = useRef<HTMLButtonElement>(null);

  const list = apps.data?.apps;
  const find = (folder: string | null) =>
    folder ? list?.find((a) => a.folder === folder) : undefined;
  const detailApp = find(detail);
  const reviewApp = find(reviewing);
  const detailId = detailApp?.id;
  const openLogs = useMemo(() => (detailId ? [detailId] : []), [detailId]);
  useLiveEvents(openLogs, !quit.isSuccess);

  const groups = useMemo(() => {
    const out: Record<Group, App[]> = { review: [], apps: [], notSetUp: [] };
    for (const app of list ?? []) out[groupOf(app)].push(app);
    return out;
  }, [list]);
  const running = (list ?? []).filter(isActive).map((a) => a.name ?? a.folder);

  // The tab is opened inside the click so the browser does not block it, and pointed at the app
  // once the start is accepted.
  const openAfter = (
    mutate: (id: string, o?: { onSuccess: () => void; onError: () => void }) => void,
    a: App,
    lastGood = false,
  ) => {
    if (!a.id) return;
    // A desktop app opens its own window, so no tab is opened for it.
    if (!lastGood && startsAsDesktop(a)) {
      mutate(a.id);
      return;
    }
    const tab = pendingTab();
    const id = a.id;
    // An app with its own sign-in link opens through HomeBase's open route, which shows "Starting"
    // until the app is up and then redirects to the link.
    const url = a.opensWithSignIn ? openRoute(id) : proxyAddress(id);
    mutate(id, { onSuccess: () => tab.go(url), onError: tab.close });
  };

  const actions: AppActions = {
    onReview: (a) => setReviewing(a.folder),
    onDetails: (a) => setDetail(a.folder),
    onStart: (a) => openAfter(start.mutate, a),
    onLastGood: (a) => openAfter(startLastGood.mutate, a, true),
    onStop: (a) => a.id && stop.mutate(a.id),
    onRestart: (a) => a.id && restart.mutate(a.id),
  };
  const busy = start.isPending || startLastGood.isPending || stop.isPending || restart.isPending;
  const actionError = start.error ?? startLastGood.error ?? stop.error ?? restart.error;
  const card = (app: App) => <AppCard key={app.folder} app={app} actions={actions} busy={busy} />;

  if (quit.isSuccess) {
    return (
      <Page header={<Toolbar title="HomeBase" />}>
        <Notice tone="info">HomeBase stopped every app and quit. You can close this tab.</Notice>
      </Page>
    );
  }

  return (
    <Page
      header={
        <Toolbar title="HomeBase">
          <Button onClick={() => setAddOpen(true)}>Add from GitHub</Button>
          <Button onClick={() => setNotificationsOpen(true)}>Notifications</Button>
          <Button onClick={() => setSettingsOpen(true)}>Settings</Button>
          <Button ref={quitButton} onClick={() => setQuitOpen(true)}>
            Quit
          </Button>
        </Toolbar>
      }
    >
      <Stack>
        {notice ? <Notice tone={noticeFailed ? 'danger' : 'info'}>{notice}</Notice> : null}
        {apps.isError ? <Notice tone="danger">{apps.error.message}</Notice> : null}
        {actionError ? <Notice tone="danger">{actionError.message}</Notice> : null}
        {orphans.data && orphans.data.length > 0 ? (
          <Notice tone="info">
            <Stack>
              <span>
                {orphans.data.length === 1
                  ? 'An app from an earlier HomeBase run is still running: '
                  : `${orphans.data.length} apps from an earlier HomeBase run are still running: `}
                {orphans.data
                  .map((o) => (o.mode === 'desktop' ? `${o.folder} (desktop app)` : o.folder))
                  .join(', ')}
                .
              </span>
              <Row>
                <Button
                  variant="danger"
                  disabled={stopOrphans.isPending}
                  onClick={() => stopOrphans.mutate(undefined)}
                >
                  Stop leftover apps
                </Button>
              </Row>
            </Stack>
          </Notice>
        ) : null}
        {apps.data && apps.data.apps.length === 0 ? (
          <Notice tone="info">
            No apps yet. Put an app folder in {apps.data.appsDir}. HomeBase {version} is running.
          </Notice>
        ) : null}
        {groups.review.length > 0 ? (
          <Section title="New, review before running">{groups.review.map(card)}</Section>
        ) : null}
        {groups.apps.length > 0 ? <Section title="Apps">{groups.apps.map(card)}</Section> : null}
        {groups.notSetUp.length > 0 ? (
          <Section title="Not set up">{groups.notSetUp.map(card)}</Section>
        ) : null}
      </Stack>
      {reviewApp && reviewApp.state === 'needs_approval' ? (
        <ApprovalDialog app={reviewApp} onClose={() => setReviewing(null)} />
      ) : null}
      {detailApp ? <AppDrawer app={detailApp} onClose={() => setDetail(null)} /> : null}
      {notificationsOpen ? (
        <NotificationsDrawer onClose={() => setNotificationsOpen(false)} />
      ) : null}
      {settingsOpen ? <SettingsDrawer onClose={() => setSettingsOpen(false)} /> : null}
      {addOpen ? (
        <AddFromGitHub
          onClose={() => setAddOpen(false)}
          onOpenSettings={() => {
            setAddOpen(false);
            setSettingsOpen(true);
          }}
        />
      ) : null}
      {quitOpen ? (
        <QuitDialog
          running={running}
          pending={quit.isPending}
          onQuit={() => quit.mutate(undefined)}
          onCancel={() => setQuitOpen(false)}
          returnFocus={quitButton}
        />
      ) : null}
    </Page>
  );
}
