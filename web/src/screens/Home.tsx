import { useMemo, useState } from 'react';
import { useApps, useLiveEvents, useReveal } from '../api/hooks';
import type { App } from '../api/types';
import { Button, Notice, Page, Section, Stack, Toolbar } from '../ui';
import { AppCard } from './AppCard';
import { ApprovalDialog } from './ApprovalDialog';
import { groupOf, type Group } from './appStatus';
import { SettingsDrawer } from './SettingsDrawer';

export interface HomeProps {
  version: string;
}

const NO_LOGS: string[] = [];

export function Home({ version }: HomeProps) {
  useLiveEvents(NO_LOGS);
  const apps = useApps();
  const reveal = useReveal();
  const [reviewing, setReviewing] = useState<string | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);

  const groups = useMemo(() => {
    const out: Record<Group, App[]> = { review: [], apps: [], notSetUp: [] };
    for (const app of apps.data?.apps ?? []) out[groupOf(app)].push(app);
    return out;
  }, [apps.data]);

  // The dialog reads the live app, so a change while it is open shows at once.
  const reviewApp = reviewing ? apps.data?.apps.find((a) => a.folder === reviewing) : undefined;
  const card = (app: App) => (
    <AppCard
      key={app.folder}
      app={app}
      onReview={(a) => setReviewing(a.folder)}
      onReveal={(a) => a.id && reveal.mutate(a.id)}
    />
  );

  return (
    <Page
      header={
        <Toolbar title="HomeBase">
          <Button onClick={() => setSettingsOpen(true)}>Settings</Button>
        </Toolbar>
      }
    >
      <Stack>
        {apps.isError ? <Notice tone="danger">{apps.error.message}</Notice> : null}
        {reveal.isError ? <Notice tone="danger">{reveal.error.message}</Notice> : null}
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
      {settingsOpen ? <SettingsDrawer onClose={() => setSettingsOpen(false)} /> : null}
    </Page>
  );
}
