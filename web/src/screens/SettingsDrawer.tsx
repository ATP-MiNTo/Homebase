import { useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import { useRevokeAll, useSaveSettings, useSettings } from '../api/hooks';
import { Button, Drawer, Notice, Row, Stack, TextField } from '../ui';
import { GitHubSettings } from './GitHubSettings';

export interface SettingsDrawerProps {
  onClose: () => void;
}

function AppsFolderForm({ initial }: { initial: string }) {
  const save = useSaveSettings();
  const [dir, setDir] = useState(initial);
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ appsDir: dir });
  };
  const fieldError = save.error instanceof ApiError && save.error.field === 'appsDir';
  return (
    <form onSubmit={onSubmit}>
      <Stack>
        <TextField
          label="Apps folder"
          hint="Every folder inside it is an app. HomeBase creates it when it is missing."
          value={dir}
          onChange={(e) => setDir(e.target.value)}
          aria-invalid={fieldError || undefined}
          spellCheck={false}
        />
        <Row>
          <Button type="submit" variant="primary" disabled={save.isPending || dir.trim() === ''}>
            Save
          </Button>
        </Row>
        {save.isError ? <Notice tone="danger">{save.error.message}</Notice> : null}
        {save.isSuccess ? (
          <Notice tone="info">Saved. The apps folder was scanned again.</Notice>
        ) : null}
      </Stack>
    </form>
  );
}

export function SettingsDrawer({ onClose }: SettingsDrawerProps) {
  const settings = useSettings();
  const revoke = useRevokeAll();
  return (
    <Drawer title="Settings" onClose={onClose}>
      <Stack>
        {settings.data ? <AppsFolderForm initial={settings.data.appsDir} /> : null}
        {settings.isError ? <Notice tone="danger">{settings.error.message}</Notice> : null}
        <GitHubSettings />
        <Row>
          <Button variant="danger" onClick={() => revoke.mutate()} disabled={revoke.isPending}>
            Sign out of all browsers
          </Button>
        </Row>
        {revoke.isSuccess ? (
          <Notice tone="info">
            Signed out. Start HomeBase again from its start script to sign in.
          </Notice>
        ) : null}
      </Stack>
    </Drawer>
  );
}
