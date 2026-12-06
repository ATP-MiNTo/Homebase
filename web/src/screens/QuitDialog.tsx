import { useRef, type RefObject } from 'react';
import { Button, Dialog, Stack } from '../ui';

export interface QuitDialogProps {
  running: string[];
  pending: boolean;
  onQuit: () => void;
  onCancel: () => void;
  returnFocus: RefObject<HTMLElement | null>;
}

/** Asks before quitting. Focus starts on Quit; Enter confirms; Esc or the backdrop cancels. */
export function QuitDialog({ running, pending, onQuit, onCancel, returnFocus }: QuitDialogProps) {
  const quitRef = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      title="Quit HomeBase?"
      onCancel={onCancel}
      onConfirm={onQuit}
      initialFocus={quitRef}
      returnFocus={returnFocus}
      actions={
        <>
          <Button onClick={onCancel}>Cancel</Button>
          <Button ref={quitRef} variant="danger" onClick={onQuit} disabled={pending}>
            Quit
          </Button>
        </>
      }
    >
      <Stack>
        {running.length === 0 ? (
          <p>No apps are running.</p>
        ) : (
          <>
            <p>These apps will stop:</p>
            <ul>
              {running.map((name) => (
                <li key={name}>{name}</li>
              ))}
            </ul>
          </>
        )}
      </Stack>
    </Dialog>
  );
}
