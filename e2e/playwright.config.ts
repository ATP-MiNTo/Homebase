import { defineConfig, devices } from '@playwright/test';

// HomeBase binds the fixed port 4300, so the specs run one at a time, each against its own
// HomeBase with its own data, apps folder and fake GitHub.
export default defineConfig({
  testDir: './specs',
  globalSetup: './global-setup.ts',
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: process.env.CI ? [['github'], ['list']] : 'list',
  // PW_CHANNEL=msedge or chrome runs against an installed browser instead of Playwright's own.
  use: { ...devices['Desktop Chrome'], channel: process.env.PW_CHANNEL, trace: 'off' },
});
