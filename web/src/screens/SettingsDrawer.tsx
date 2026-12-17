import { useState, type FormEvent } from 'react';
import { ApiError } from '../api/client';
import {
  useRevokeAll,
  useSaveSettings,
  useSetNotifyWindow,
  useSetStartAtLogin,
  useSettings,
} from '../api/hooks';
import type { LoginItem } from '../api/types';
import { Button, Checkbox, Drawer, Notice, Row, Slider, Stack, TextField } from '../ui';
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

function StartAtLogin({ item }: { item: LoginItem }) {
  const set = useSetStartAtLogin();
  if (!item.supported) return null;
  return (
    <Stack>
      <Checkbox
        label="Start HomeBase when I sign in"
        hint="HomeBase starts in the tray, without opening the browser."
        checked={item.enabled}
        disabled={set.isPending}
        onChange={(e) => set.mutate(e.target.checked)}
      />
      {item.enabled && !item.current ? (
        <Notice tone="info">
          HomeBase moved since this was turned on. Turn it off and on again to update it.
        </Notice>
      ) : null}
      {set.isError ? <Notice tone="danger">{set.error.message}</Notice> : null}
    </Stack>
  );
}

/** The windows the server accepts, in minutes. */
const WINDOW_STOPS = [10, 15, 20, 30, 45, 60, 90, 120];

function formatWindow(minutes: number): string {
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  const parts = [
    h > 0 ? `${h} ${h === 1 ? 'hour' : 'hours'}` : '',
    m > 0 ? `${m} ${m === 1 ? 'minute' : 'minutes'}` : '',
  ];
  return parts.filter(Boolean).join(' ');
}

function NotifyWindow({ minutes }: { minutes: number }) {
  const set = useSetNotifyWindow();
  const [resets, setResets] = useState(0);
  return (
    <Stack>
      <Slider
        // Every failed save remounts the slider, so it shows the saved value again.
        key={resets}
        label="Show the tray dot for new notifications for"
        hint="Opening Notifications clears the dot."
        stops={WINDOW_STOPS}
        value={minutes}
        format={formatWindow}
        onCommit={(v) => set.mutate(v, { onError: () => setResets((n) => n + 1) })}
      />
      {set.isError ? <Notice tone="danger">{set.error.message}</Notice> : null}
    </Stack>
  );
}

export function SettingsDrawer({ onClose }: SettingsDrawerProps) {
  const settings = useSettings();
  const revoke = useRevokeAll();
  return (
    <Drawer title="Settings" onClose={onClose}>
      <Stack>
        {settings.data ? <AppsFolderForm initial={settings.data.appsDir} /> : null}
        {settings.data ? <StartAtLogin item={settings.data.loginItem} /> : null}
        {settings.data ? <NotifyWindow minutes={settings.data.notifyWindowMinutes} /> : null}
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
