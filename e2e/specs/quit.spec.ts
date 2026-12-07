import { approve, card, expect, start, test } from '../support/homebase';

test('the quit dialog cancels with Esc and the backdrop, and Enter stops every app', async ({
  page,
  hb,
}) => {
  hb.origin('me', 'demo', { id: 'demo', name: 'Demo' });
  hb.cloneIntoApps('me', 'demo');
  await approve(page, 'Demo');
  const app = await start(page, 'Demo');
  await expect(app.locator('body')).toContainText('testapp');
  await expect(card(page, 'Demo').getByText('Running', { exact: true })).toBeVisible();

  const quit = page.getByRole('button', { name: 'Quit', exact: true });
  await quit.click();
  const dialog = page.getByRole('dialog', { name: 'Quit HomeBase?' });
  await expect(dialog).toContainText('Demo');
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect(quit).toBeFocused();

  await quit.click();
  await page.getByTestId('dialog-backdrop').click({ position: { x: 5, y: 5 } });
  await expect(dialog).toBeHidden();

  await quit.click();
  await page.keyboard.press('Enter');
  await expect(page.getByText('HomeBase stopped every app and quit')).toBeVisible();
  expect(await hb.exited()).toBe(0);
  const gone = await app.goto('http://demo.localhost:4300/').then(
    () => false,
    () => true,
  );
  expect(gone).toBe(true);
});
