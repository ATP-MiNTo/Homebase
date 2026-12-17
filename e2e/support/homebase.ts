import { test as base, expect, type Locator, type Page } from '@playwright/test';
import { spawn, spawnSync, type ChildProcess } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { BIN, TESTAPP, exe } from './paths';

const GIT_ENV = {
  ...process.env,
  GIT_AUTHOR_NAME: 'e2e',
  GIT_AUTHOR_EMAIL: 'e2e@example.test',
  GIT_COMMITTER_NAME: 'e2e',
  GIT_COMMITTER_EMAIL: 'e2e@example.test',
  GIT_TERMINAL_PROMPT: '0',
};

export function git(cwd: string, ...args: string[]): string {
  const r = spawnSync('git', ['-C', cwd, ...args], { env: GIT_ENV, encoding: 'utf8' });
  if (r.status !== 0) throw new Error(`git ${args.join(' ')}: ${r.stderr}`);
  return r.stdout.trim();
}

export interface Manifest {
  id: string;
  name: string;
  args?: string[];
}

export function manifest(m: Manifest): string {
  const cmd = [TESTAPP, ...(m.args ?? [])];
  return JSON.stringify(
    { protocol: 1, id: m.id, name: m.name, branch: 'main', start: { unix: cmd, windows: cmd } },
    null,
    2,
  );
}

/** One HomeBase for one test: its own data, home, apps folder and fake GitHub repositories. */
export class HomeBase {
  readonly root = mkdtempSync(join(tmpdir(), 'hb-e2e-'));
  readonly home = join(this.root, 'home');
  readonly apps = join(this.home, 'HomeBase', 'apps');
  readonly repos = join(this.root, 'repos');
  readonly work = join(this.root, 'work');
  private proc: ChildProcess | null = null;
  url = '';

  constructor() {
    for (const d of [this.home, this.apps, this.repos, this.work])
      mkdirSync(d, { recursive: true });
  }

  async start(): Promise<string> {
    const env = { ...process.env, HOME: this.home, USERPROFILE: this.home };
    const proc = spawn(
      join(BIN, exe('homebase')),
      [
        '--data-dir',
        join(this.root, 'data'),
        '--no-browser',
        '--no-tray',
        '--fake',
        '--fake-repos',
        this.repos,
      ],
      { env, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    this.proc = proc;
    let out = '';
    proc.stdout?.on('data', () => {});
    this.url = await new Promise<string>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error(`HomeBase did not start:\n${out}`)), 20_000);
      proc.stderr?.on('data', (b: Buffer) => {
        out += b.toString();
        const m = /Open (http\S+)/.exec(out);
        if (m) {
          clearTimeout(timer);
          resolve(m[1]!);
        }
      });
      proc.on('exit', (code) => reject(new Error(`HomeBase exited with ${code}:\n${out}`)));
    });
    return this.url;
  }

  /** Waits for HomeBase to end by itself, as after Quit. */
  async exited(ms = 20_000): Promise<number | null> {
    const p = this.proc;
    if (!p || p.exitCode !== null) return p?.exitCode ?? null;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('HomeBase still running')), ms);
      p.on('exit', (code) => {
        clearTimeout(timer);
        resolve(code);
      });
    });
  }

  async stop(): Promise<void> {
    const p = this.proc;
    if (p && p.exitCode === null) {
      const done = new Promise((r) => p.on('exit', r));
      p.kill();
      await done;
    }
    rmSync(this.root, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }

  /**
   * Makes a bare origin at repos/<owner>/<name>.git with one commit holding homebase.json, and
   * a working clone to push later commits from. Returns the working clone.
   */
  origin(owner: string, name: string, m: Manifest): string {
    const bare = join(this.repos, owner, `${name}.git`);
    mkdirSync(join(this.repos, owner), { recursive: true });
    git(this.root, 'init', '-q', '--bare', '-b', 'main', bare);
    const pusher = join(this.work, name);
    git(this.root, 'clone', '-q', bare, pusher);
    writeFileSync(join(pusher, 'homebase.json'), manifest(m));
    git(pusher, 'add', '.');
    git(pusher, 'commit', '-q', '-m', 'first');
    git(pusher, 'push', '-q', 'origin', 'main');
    return pusher;
  }

  /** Clones an origin into the apps folder, as the owner would by hand. */
  cloneIntoApps(owner: string, name: string): string {
    const dest = join(this.apps, name);
    git(this.root, 'clone', '-q', join(this.repos, owner, `${name}.git`), dest);
    return dest;
  }

  /** Commits files in a working clone and pushes them. */
  push(pusher: string, files: Record<string, string | null>, message: string): void {
    for (const [file, content] of Object.entries(files)) {
      if (content === null) git(pusher, 'rm', '-q', file);
      else {
        writeFileSync(join(pusher, file), content);
        git(pusher, 'add', file);
      }
    }
    git(pusher, 'commit', '-q', '-m', message);
    git(pusher, 'push', '-q', 'origin', 'main');
  }
}

export function card(page: Page, name: string): Locator {
  return page.locator('article', { has: page.getByRole('heading', { name, exact: true }) });
}

/** Approves an app from its card. */
export async function approve(page: Page, name: string): Promise<void> {
  await card(page, name).getByRole('button', { name: 'Review' }).click();
  await page
    .getByRole('dialog', { name: `Run ${name}?` })
    .getByRole('button', { name: 'Approve' })
    .click();
  await expect(card(page, name).getByText('Stopped', { exact: true })).toBeVisible();
}

/** Presses Start and returns the tab HomeBase opens for the app. */
export async function start(page: Page, name: string, button = 'Start'): Promise<Page> {
  const popup = page.waitForEvent('popup');
  await card(page, name).getByRole('button', { name: button }).click();
  return popup;
}

export const test = base.extend<{ hb: HomeBase }>({
  hb: async ({ page }, use) => {
    const hb = new HomeBase();
    try {
      await page.goto(await hb.start());
      await expect(page.getByRole('heading', { name: 'HomeBase' })).toBeVisible();
      await use(hb);
    } finally {
      await hb.stop();
    }
  },
});

export { expect };
