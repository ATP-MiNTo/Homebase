import { useRef } from 'react';
import { ApiError } from '../api/client';
import { useApprove } from '../api/hooks';
import type { App } from '../api/types';
import { Button, Code, Dialog, Meta, Notice, Stack } from '../ui';

export interface ApprovalDialogProps {
  app: App;
  onClose: () => void;
}

function errorText(err: unknown): string {
  if (err instanceof ApiError && err.code === 'fingerprint_changed')
    return 'The app changed while this was open. Close and review it again.';
  return err instanceof Error ? err.message : 'Approval failed.';
}

/** Shows exactly what will run, and stores the approval of that exact fingerprint. */
export function ApprovalDialog({ app, onClose }: ApprovalDialogProps) {
  const approve = useApprove();
  const cancelRef = useRef<HTMLButtonElement>(null);
  const id = app.id ?? '';
  const submit = () => {
    if (!app.fingerprint || approve.isPending) return;
    approve.mutate({ id, fingerprint: app.fingerprint }, { onSuccess: onClose });
  };
  return (
    <Dialog
      title={`Run ${app.name ?? id}?`}
      onCancel={onClose}
      initialFocus={cancelRef}
      actions={
        <>
          <Button ref={cancelRef} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" onClick={submit} disabled={approve.isPending}>
            Approve
          </Button>
        </>
      }
    >
      <Stack>
        <p>
          HomeBase runs this command in the app folder when you press Start. Approve it only if you
          trust this app.{' '}
          {app.notifications
            ? 'This app also asks to receive messages from the apps listed below.'
            : null}
        </p>
        <Meta label="Folder">{app.folder}</Meta>
        <Meta label="Origin">{app.origin ? <Code>{app.origin}</Code> : 'No remote'}</Meta>
        <Meta label="Branch">{app.branch}</Meta>
        <Meta label="Command">
          <Stack>
            {(app.command ?? []).map((arg, i) => (
              <Code key={i}>{arg}</Code>
            ))}
          </Stack>
        </Meta>
        {app.desktop ? (
          <p>
            Runs the installed program at <Code>{app.desktop}</Code> when it is installed, instead
            of the command above.
          </p>
        ) : null}
        {app.desktopUpdate ? (
          <p>
            Can replace its own program with updates it verifies itself. HomeBase restarts it after
            the install.
          </p>
        ) : null}
        <Meta label="Address">{app.direct ? `Own port ${app.port ?? ''}` : app.address}</Meta>
        {app.notifications ? (
          <>
            <Meta label="Can be notified by">
              {app.notifications.from.includes('*')
                ? 'Any app on this computer'
                : app.notifications.from.join(', ')}
            </Meta>
            <Meta label="Message types">{app.notifications.accepts.join(', ')}</Meta>
            <Meta label="Webhook path">
              <Code>{app.notifications.webhook}</Code>
            </Meta>
          </>
        ) : null}
        {app.approvalChanged ? (
          <Notice tone="info">This replaces your earlier approval, because the app changed.</Notice>
        ) : null}
        {approve.isError ? <Notice tone="danger">{errorText(approve.error)}</Notice> : null}
      </Stack>
    </Dialog>
  );
}
