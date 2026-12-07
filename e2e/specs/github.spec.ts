import { expect, test } from '../support/homebase';

test('sign in to the fake GitHub and clone a private repository', async ({ page, hb }) => {
  hb.origin('octo', 'private-tool', { id: 'tool', name: 'Tool' });
  hb.origin('octo', 'site', { id: 'site', name: 'Site' });

  await page.getByRole('button', { name: 'Add from GitHub' }).click();
  await page.getByRole('button', { name: 'Open Settings' }).click();
  const settings = page.getByRole('dialog', { name: 'Settings' });
  await settings.getByLabel('Client ID').fill('Iv1.e2e');
  await settings.getByLabel('Client secret').fill('e2e-secret');
  await settings.getByRole('button', { name: 'Save GitHub App' }).click();
  await settings.getByRole('link', { name: 'Sign in with GitHub' }).click();

  await expect(page.getByText('Signed in to GitHub.')).toBeVisible();
  await expect(page).toHaveURL('http://homebase.localhost:4300/');
  await expect(page.getByRole('dialog', { name: 'Settings' })).toContainText('octo-fake');
  await page
    .getByRole('dialog', { name: 'Settings' })
    .getByRole('button', { name: 'Close' })
    .click();

  await page.getByRole('button', { name: 'Add from GitHub' }).click();
  const add = page.getByRole('dialog', { name: 'Add from GitHub' });
  await add.getByLabel('Search repositories').fill('tool');
  const list = add.getByRole('list', { name: 'Repositories' });
  await expect(list.getByRole('listitem')).toHaveCount(1);
  await expect(list).toContainText('octo/private-tool (private)');
  await list.getByRole('button', { name: 'Clone private-tool' }).click();
  await expect(add.getByText('Cloned into')).toBeVisible();
  await add.getByRole('button', { name: 'Close' }).click();

  const review = page.getByRole('region', { name: 'New, review before running' });
  await expect(review.getByRole('heading', { name: 'Tool' })).toBeVisible();
});
