import { approve, card, expect, start, test } from '../support/homebase';

test('a dropped folder is reviewed, started and keeps its browser data across a restart', async ({
  page,
  hb,
}) => {
  hb.origin('me', 'demo', { id: 'demo', name: 'Demo' });
  hb.cloneIntoApps('me', 'demo');

  const review = page.getByRole('region', { name: 'New, review before running' });
  await expect(
    card(review.page(), 'Demo').getByText('Needs review', { exact: true }),
  ).toBeVisible();
  await approve(page, 'Demo');

  let app = await start(page, 'Demo');
  await expect(app).toHaveURL('http://demo.localhost:4300/');
  await expect(app.locator('body')).toContainText('testapp host=127.0.0.1:');
  const firstPort = /port=(\d+)/.exec(await app.locator('body').innerText())?.[1];
  await app.evaluate(() => localStorage.setItem('kept', 'yes'));
  await app.close();
  await expect(card(page, 'Demo').getByText('Running', { exact: true })).toBeVisible();
  await expect(card(page, 'Demo').getByText('Up to date', { exact: true })).toBeVisible();

  await card(page, 'Demo').getByRole('button', { name: 'Stop' }).click();
  await expect(card(page, 'Demo').getByText('Stopped', { exact: true })).toBeVisible();
  app = await start(page, 'Demo');
  await expect(app.locator('body')).toContainText('testapp host=');
  const secondPort = /port=(\d+)/.exec(await app.locator('body').innerText())?.[1];
  expect(secondPort).toBeTruthy();
  expect(firstPort).toBeTruthy();
  // The app may get any free port; its address and so its browser data stay the same.
  expect(await app.evaluate(() => localStorage.getItem('kept'))).toBe('yes');
});
