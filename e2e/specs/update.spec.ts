import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { approve, card, expect, manifest, start, test } from '../support/homebase';

test('an update is skipped while the folder has local changes', async ({ page, hb }) => {
  const pusher = hb.origin('me', 'notes', { id: 'notes', name: 'Notes' });
  const dir = hb.cloneIntoApps('me', 'notes');
  await approve(page, 'Notes');
  hb.push(pusher, { 'new.txt': 'upstream' }, 'upstream change');
  writeFileSync(join(dir, 'scratch.txt'), 'mine');

  const app = await start(page, 'Notes');
  await app.close();
  await expect(card(page, 'Notes').getByText('Running', { exact: true })).toBeVisible();
  await expect(
    card(page, 'Notes').getByText('Not updated: the folder has local changes'),
  ).toBeVisible();
});

test('a broken update offers the last working version, which runs', async ({ page, hb }) => {
  const pusher = hb.origin('me', 'shop', {
    id: 'shop',
    name: 'Shop',
    args: ['--fail-if-file', 'broken.txt'],
  });
  hb.cloneIntoApps('me', 'shop');
  await approve(page, 'Shop');
  (await start(page, 'Shop')).close();
  await expect(card(page, 'Shop').getByText('Running', { exact: true })).toBeVisible();
  await card(page, 'Shop').getByRole('button', { name: 'Stop' }).click();
  await expect(card(page, 'Shop').getByText('Stopped', { exact: true })).toBeVisible();

  hb.push(pusher, { 'broken.txt': 'x' }, 'break the build');
  (await start(page, 'Shop')).close();
  await expect(card(page, 'Shop').getByText('Failed', { exact: true })).toBeVisible();
  await expect(card(page, 'Shop').getByText('Updated', { exact: true })).toBeVisible();

  const app = await start(page, 'Shop', 'Run last working version');
  await expect(app.locator('body')).toContainText('testapp host=');
  await expect(card(page, 'Shop').getByText('Running', { exact: true })).toBeVisible();
  await expect(card(page, 'Shop').getByText('Last working version', { exact: true })).toBeVisible();
});

test('a start command changed by an update asks for approval again', async ({ page, hb }) => {
  const pusher = hb.origin('me', 'blog', { id: 'blog', name: 'Blog' });
  hb.cloneIntoApps('me', 'blog');
  await approve(page, 'Blog');
  hb.push(
    pusher,
    { 'homebase.json': manifest({ id: 'blog', name: 'Blog', args: ['--child'] }) },
    'new command',
  );

  await card(page, 'Blog').getByRole('button', { name: 'Start' }).click();
  const review = page.getByRole('region', { name: 'New, review before running' });
  await expect(review.getByRole('heading', { name: 'Blog' })).toBeVisible();
  await card(page, 'Blog').getByRole('button', { name: 'Review' }).click();
  await expect(page.getByRole('dialog', { name: 'Run Blog?' })).toContainText('--child');
});
