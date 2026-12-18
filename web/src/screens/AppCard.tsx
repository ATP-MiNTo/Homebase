import type { App } from '../api/types';
import { Button, ButtonLink, Card, Code, LogView, Meta, Row, StatusPill } from '../ui';
import {
  canStart,
  isActive,
  openAddress,
  problemOf,
  statusOf,
  updateText,
  windowText,
} from './appStatus';

/** Shown instead of Stop and Restart while an update installs. Same words as the API's 409. */
const INSTALLING = 'Installing an update. It stops by itself when the install ends.';

export interface AppActions {
  onReview: (app: App) => void;
  onStart: (app: App) => void;
  onStop: (app: App) => void;
  onRestart: (app: App) => void;
  onDetails: (app: App) => void;
  onLastGood?: (app: App) => void;
}

export interface AppCardProps {
  app: App;
  actions: AppActions;
  busy?: boolean;
}

export function AppCard({ app, actions, busy = false }: AppCardProps) {
  const status = statusOf(app.state);
  const problem = problemOf(app);
  const update = updateText(app);
  const windowLine = windowText(app);
  const titleId = `app-${app.folder}`;
  const subtitle = app.address ?? (app.name ? app.folder : undefined);
  const runnable = Boolean(app.id);
  // An install run cannot be stopped; it ends by itself.
  const installing = app.installing === true;
  return (
    <Card
      labelledBy={titleId}
      title={app.name ?? app.folder}
      subtitle={subtitle ? <Code>{subtitle}</Code> : undefined}
      status={<StatusPill tone={status.tone} label={status.label} />}
      actions={
        runnable ? (
          <Row>
            {app.state === 'needs_approval' ? (
              <Button variant="primary" onClick={() => actions.onReview(app)}>
                Review
              </Button>
            ) : null}
            {canStart(app) ? (
              <Button variant="primary" disabled={busy} onClick={() => actions.onStart(app)}>
                Start
              </Button>
            ) : null}
            {app.offerLastGood && canStart(app) && actions.onLastGood ? (
              <Button disabled={busy} onClick={() => actions.onLastGood?.(app)}>
                Run last working version
              </Button>
            ) : null}
            {app.state === 'running' && openAddress(app) ? (
              <ButtonLink href={openAddress(app)} target="_blank" rel="noopener noreferrer">
                Open
              </ButtonLink>
            ) : null}
            {isActive(app) && app.state !== 'stopping' && !installing ? (
              <Button variant="danger" disabled={busy} onClick={() => actions.onStop(app)}>
                Stop
              </Button>
            ) : null}
            {app.state === 'running' && !installing ? (
              <Button disabled={busy} onClick={() => actions.onRestart(app)}>
                Restart
              </Button>
            ) : null}
            {app.state !== 'duplicate_id' ? (
              <Button variant="ghost" onClick={() => actions.onDetails(app)}>
                Details
              </Button>
            ) : null}
          </Row>
        ) : undefined
      }
    >
      {app.branch ? <Meta label="Branch">{app.branch}</Meta> : null}
      {update ? <Meta label="Update">{update}</Meta> : null}
      {windowLine ? <p>{windowLine}</p> : null}
      {problem ? <p>{problem}</p> : null}
      {installing ? <p>{INSTALLING}</p> : null}
      {app.lastLines && app.lastLines.length > 0 && app.state === 'failed' ? (
        <LogView lines={app.lastLines} label={`Last lines of ${app.name ?? app.folder}`} />
      ) : null}
    </Card>
  );
}
