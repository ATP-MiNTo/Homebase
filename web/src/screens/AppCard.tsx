import type { App } from '../api/types';
import { Button, Card, Code, Meta, StatusPill } from '../ui';
import { problemOf, statusOf } from './appStatus';

export interface AppCardProps {
  app: App;
  onReview?: (app: App) => void;
  onReveal?: (app: App) => void;
}

export function AppCard({ app, onReview, onReveal }: AppCardProps) {
  const status = statusOf(app.state);
  const problem = problemOf(app);
  const titleId = `app-${app.folder}`;
  const review = app.state === 'needs_approval' && app.id && onReview;
  const reveal = app.id && onReveal && app.state !== 'duplicate_id';
  const subtitle = app.address ?? (app.name ? app.folder : undefined);
  return (
    <Card
      labelledBy={titleId}
      title={app.name ?? app.folder}
      subtitle={subtitle ? <Code>{subtitle}</Code> : undefined}
      status={<StatusPill tone={status.tone} label={status.label} />}
      actions={
        review || reveal ? (
          <>
            {review ? (
              <Button variant="primary" onClick={() => onReview(app)}>
                Review
              </Button>
            ) : null}
            {reveal ? (
              <Button variant="ghost" onClick={() => onReveal(app)}>
                Open folder
              </Button>
            ) : null}
          </>
        ) : undefined
      }
    >
      {app.branch ? <Meta label="Branch">{app.branch}</Meta> : null}
      {problem ? <p>{problem}</p> : null}
    </Card>
  );
}
