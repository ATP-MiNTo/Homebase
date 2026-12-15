import type { App, AppState } from '../api/types';
import type { Tone } from '../ui';

const STATUS: Record<AppState, { label: string; tone: Tone }> = {
  not_set_up: { label: 'Not set up', tone: 'neutral' },
  invalid: { label: 'Invalid', tone: 'danger' },
  duplicate_id: { label: 'Duplicate id', tone: 'danger' },
  needs_approval: { label: 'Needs review', tone: 'warning' },
  stopped: { label: 'Stopped', tone: 'neutral' },
  updating: { label: 'Updating', tone: 'info' },
  building: { label: 'Starting', tone: 'info' },
  running: { label: 'Running', tone: 'success' },
  stopping: { label: 'Stopping', tone: 'info' },
  failed: { label: 'Failed', tone: 'danger' },
};

export function statusOf(state: AppState): { label: string; tone: Tone } {
  return STATUS[state];
}

export type Group = 'review' | 'apps' | 'notSetUp';

/** Which Home section an app belongs to. */
export function groupOf(app: App): Group {
  if (app.state === 'needs_approval') return 'review';
  if (app.state === 'not_set_up') return 'notSetUp';
  return 'apps';
}

/** The line that explains a state the owner has to act on, if any. */
export function problemOf(app: App): string | undefined {
  switch (app.state) {
    case 'invalid':
      return app.manifestError
        ? `homebase.json: ${app.manifestError.field ? `${app.manifestError.field}: ` : ''}${app.manifestError.message}`
        : 'homebase.json cannot be read.';
    case 'duplicate_id':
      return `Another folder uses the id "${app.id ?? ''}". Change one of them.`;
    case 'not_set_up':
      return app.manifestError?.message ?? 'No homebase.json in this folder.';
    case 'needs_approval':
      return app.approvalChanged
        ? 'The start command, desktop program, origin or port changed since you approved it.'
        : undefined;
    default:
      return app.message;
  }
}

/** States in which the app has a process or is about to. */
export function isActive(app: App): boolean {
  return (
    app.state === 'updating' ||
    app.state === 'building' ||
    app.state === 'running' ||
    app.state === 'stopping'
  );
}

export function canStart(app: App): boolean {
  return app.state === 'stopped' || app.state === 'failed';
}

/** The app's HomeBase address. A direct app is also opened here first: HomeBase shows
 * "Starting" until it is up, then sends the browser to its own port. */
export function proxyAddress(id: string): string {
  // HomeBase's port is fixed: it never moves.
  return `http://${id}.localhost:4300`;
}

/** HomeBase's open route for an app with its own sign-in link: HomeBase asks the app for the link
 * and redirects to it. It is on the page's own origin, so a click or the tab Start opened can use it. */
export function openRoute(id: string): string {
  return `/api/apps/${id}/open`;
}

/** Where Open goes for a running app. */
export function openAddress(app: App): string | undefined {
  return app.opensWithSignIn && app.id ? openRoute(app.id) : app.address;
}

const UPDATE: Record<string, string> = {
  up_to_date: 'Up to date',
  fast_forward: 'Updated',
  return_to_branch: 'Back on its branch',
  rollback: 'Last working version',
  desktop_app: 'Desktop app, updates itself',
  skip_offline: 'Not updated: offline',
  skip_no_access: 'Not updated: no access to the repository',
  skip_blocked: "Not updated: SSH remote blocked by the repo's git config (use an https remote)",
  skip_fetch_failed: 'Not updated: git fetch failed (see the HomeBase log)',
  skip_local_changes: 'Not updated: the folder has local changes',
  skip_other_branch: 'Not updated: another branch is checked out',
  skip_diverged: 'Not updated: local commits differ from the remote',
};

export function updateText(app: App): string | undefined {
  return app.update ? UPDATE[app.update] : undefined;
}

/** True when Start will run the installed desktop build, which opens its own window: the page
 * then has no tab to open. "Run last working version" is always a source run. */
export function startsAsDesktop(app: App): boolean {
  return Boolean(app.desktop) && app.desktopAvailable === true;
}

/** The line for a running desktop app, which has its own window. */
export function windowText(app: App): string | undefined {
  return app.state === 'running' && app.runMode === 'desktop'
    ? 'Running in its own window'
    : undefined;
}
