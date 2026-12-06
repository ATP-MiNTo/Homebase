import { spawnSync } from 'node:child_process';
import { cpSync, mkdirSync, readdirSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { BIN, ROOT, exe } from './support/paths';

function run(cmd: string, args: string[], cwd: string) {
  const win = process.platform === 'win32' && cmd === 'pnpm';
  const r = win
    ? spawnSync('cmd.exe', ['/d', '/s', '/c', cmd, ...args], { cwd, stdio: 'inherit' })
    : spawnSync(cmd, args, { cwd, stdio: 'inherit' });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(' ')} failed`);
}

/** Builds the page, the e2e HomeBase binary (with --fake) and the test app once per run. */
export default function globalSetup() {
  run('pnpm', ['-C', 'web', 'build'], ROOT);
  const target = join(ROOT, 'server', 'web');
  for (const name of readdirSync(target)) {
    if (name !== '.gitkeep') rmSync(join(target, name), { recursive: true, force: true });
  }
  cpSync(join(ROOT, 'web', 'dist'), target, { recursive: true });
  mkdirSync(BIN, { recursive: true });
  const server = join(ROOT, 'server');
  run('go', ['build', '-tags', 'e2e', '-o', join(BIN, exe('homebase')), './cmd/homebase'], server);
  run('go', ['build', '-o', join(BIN, exe('testapp')), './internal/testutil/testapp'], server);
}
