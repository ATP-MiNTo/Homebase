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
        ? 'The start command, origin or port changed since you approved it.'
        : undefined;
    default:
      return app.message;
  }
}
