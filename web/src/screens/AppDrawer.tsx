import { useClearLogs, useForgetApproval, useLogs, useReveal, useRuns } from '../api/hooks';
import type { App, Run } from '../api/types';
import { Button, Code, Drawer, LogView, Meta, Notice, Row, Stack } from '../ui';
import { statusOf, updateText } from './appStatus';

export interface AppDrawerProps {
  app: App;
  onClose: () => void;
}

function when(iso: string | undefined): string {
  return iso ? new Date(iso).toLocaleString() : '';
}

function runText(r: Run): string {
  const end =
    r.endedAt === undefined
      ? 'running'
      : r.exitCode === undefined
        ? `ended ${when(r.endedAt)}`
        : `exit ${r.exitCode} at ${when(r.endedAt)}`;
  return `${when(r.startedAt)}: ${r.readyAt ? 'ready' : 'not ready'}, ${end}, commit ${r.commit.slice(0, 8) || 'unknown'}`;
}

/** Details of one app: live log, runs, what it runs, and approval and folder actions. */
export function AppDrawer({ app, onClose }: AppDrawerProps) {
  const id = app.id ?? '';
  const lines = useLogs(id);
  const runs = useRuns(id);
  const clear = useClearLogs();
  const forget = useForgetApproval();
  const reveal = useReveal();
  const update = updateText(app);
  return (
    <Drawer title={app.name ?? app.folder} onClose={onClose}>
      <Stack>
        <Meta label="State">{statusOf(app.state).label}</Meta>
        {app.address ? <Meta label="Address">{app.address}</Meta> : null}
        <Meta label="Folder">{app.folder}</Meta>
        {app.origin ? <Meta label="Origin">{app.origin}</Meta> : null}
        {app.branch ? <Meta label="Branch">{app.branch}</Meta> : null}
        {update ? <Meta label="Last update">{update}</Meta> : null}
        {app.command ? (
          <Meta label="Command">
            <Code>{app.command.join(' ')}</Code>
          </Meta>
        ) : null}
        <LogView lines={lines} label={`Log of ${app.name ?? app.folder}`} />
        <Row>
          <Button onClick={() => clear.mutate(id)} disabled={clear.isPending}>
            Clear log
          </Button>
          <Button variant="ghost" onClick={() => reveal.mutate(id)}>
            Open folder
          </Button>
          {app.state !== 'needs_approval' ? (
            <Button variant="danger" onClick={() => forget.mutate(id)} disabled={forget.isPending}>
              Forget approval
            </Button>
          ) : null}
        </Row>
        {reveal.isError ? <Notice tone="danger">{reveal.error.message}</Notice> : null}
        {forget.isError ? <Notice tone="danger">{forget.error.message}</Notice> : null}
        <section aria-label="Runs">
          {runs.data && runs.data.length > 0 ? (
            <ol>
              {runs.data.map((r) => (
                <li key={r.id}>{runText(r)}</li>
              ))}
            </ol>
          ) : (
            <p>No runs yet.</p>
          )}
        </section>
      </Stack>
    </Drawer>
  );
}
