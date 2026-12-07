// Starts HomeBase: checks Go and Node, rebuilds only when the sources changed, then runs the
// binary with this script's arguments (TECH_SPEC 4.1). It never runs git.
import { spawn, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import { join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));
const isWindows = process.platform === 'win32';
const bin = join(root, 'bin', isWindows ? 'homebase.exe' : 'homebase');
const hashFile = join(root, '.build-hash');

function fail(message) {
  console.error(`HomeBase: ${message}`);
  process.exit(1);
}

/**
 * pnpm is a .cmd shim on Windows, which Node only runs through cmd.exe. The arguments are fixed
 * literals of this script, so they are passed to cmd.exe as is, without a shell option.
 */
function viaCmd(cmd, args) {
  return isWindows && cmd === 'pnpm' ? ['cmd.exe', ['/d', '/s', '/c', cmd, ...args]] : [cmd, args];
}

function tool(name, list) {
  const [cmd, args] = viaCmd(name, list);
  const r = spawnSync(cmd, args, { cwd: root, encoding: 'utf8' });
  if (r.error || r.status !== 0) return null;
  return r.stdout.trim();
}

/** Compares dotted versions numerically. */
export function versionAtLeast(have, want) {
  const a = have.split('.').map(Number);
  const b = want.split('.').map(Number);
  for (let i = 0; i < Math.max(a.length, b.length); i += 1) {
    const x = a[i] ?? 0;
    const y = b[i] ?? 0;
    if (x !== y) return x > y;
  }
  return true;
}

function checkTools() {
  const version = readFileSync(join(root, 'VERSION'), 'utf8').trim();
  if (!/^\d+\.\d+\.\d+$/.test(version)) fail(`VERSION must look like 1.2.3, found "${version}".`);

  const goMod = readFileSync(join(root, 'server', 'go.mod'), 'utf8');
  const goWant = /^go (\S+)$/m.exec(goMod)?.[1] ?? '0';
  const goEnv = tool('go', ['env', 'GOVERSION']);
  if (!goEnv) fail(`Go ${goWant} or newer is needed. Install it from https://go.dev/dl/`);
  const goHave = goEnv.replace(/^go/, '').split(/\s/)[0];
  if (!versionAtLeast(goHave, goWant)) fail(`Go ${goWant} or newer is needed, found ${goHave}.`);

  const nodeWant = readFileSync(join(root, '.nvmrc'), 'utf8').trim().replace(/^v/, '');
  if (!versionAtLeast(process.versions.node, nodeWant)) {
    fail(`Node ${nodeWant} or newer is needed, found ${process.versions.node}.`);
  }
  // pnpm is a .cmd shim on Windows, which only runs through the command interpreter.
  if (!tool('pnpm', ['--version'])) {
    fail('pnpm is needed. Run "corepack enable" or see https://pnpm.io/installation');
  }
  return version;
}

const SKIP = new Set(['node_modules', 'dist', '.vite', 'coverage']);

function listFiles(dir, out) {
  for (const name of readdirSync(dir).sort()) {
    if (SKIP.has(name)) continue;
    const path = join(dir, name);
    if (relative(root, path).split(/[\/]/).join('/') === 'server/web') continue;
    if (statSync(path).isDirectory()) listFiles(path, out);
    else out.push(path);
  }
  return out;
}

/** A hash of everything that goes into the build, so it rebuilds only when something changed. */
export function sourceHash() {
  const files = [
    ...listFiles(join(root, 'web'), []),
    ...listFiles(join(root, 'server'), []),
    ...listFiles(join(root, 'api'), []),
    ...[
      'VERSION',
      'package.json',
      'pnpm-lock.yaml',
      'pnpm-workspace.yaml',
      'go.work',
      '.nvmrc',
    ].map((f) => join(root, f)),
  ];
  const h = createHash('sha256');
  for (const f of files) {
    if (!existsSync(f)) continue;
    h.update(relative(root, f).split(/[\/]/).join('/'));
    h.update('\0');
    h.update(readFileSync(f));
    h.update('\0');
  }
  return h.digest('hex');
}

function step(label, name, list, cwd = root) {
  console.log(`==> ${label}`);
  const [cmd, args] = viaCmd(name, list);
  const r = spawnSync(cmd, args, { cwd, stdio: 'inherit' });
  if (r.status !== 0) fail(`${label} failed.`);
}

function build(version) {
  step('pnpm install', 'pnpm', ['install', '--frozen-lockfile']);
  step('web build', 'pnpm', ['-C', 'web', 'build']);
  console.log('==> embed web build');
  const target = join(root, 'server', 'web');
  for (const name of readdirSync(target)) {
    if (name !== '.gitkeep') rmSync(join(target, name), { recursive: true, force: true });
  }
  cpSync(join(root, 'web', 'dist'), target, { recursive: true });
  mkdirSync(join(root, 'bin'), { recursive: true });
  step(
    'go build',
    'go',
    ['build', '-trimpath', '-ldflags', `-X main.version=${version}`, '-o', bin, './cmd/homebase'],
    join(root, 'server'),
  );
}

/** Adds the repository's Connector folder as the default apps folder unless one is given. */
export function binArgs(args) {
  const given = args.some((a) => a === '--apps-dir' || a.startsWith('--apps-dir='));
  return given ? args : ['--apps-dir', join(root, 'Connector'), ...args];
}

function main() {
  const version = checkTools();
  const hash = sourceHash();
  const previous = existsSync(hashFile) ? readFileSync(hashFile, 'utf8').trim() : '';
  if (previous !== hash || !existsSync(bin)) {
    build(version);
    writeFileSync(hashFile, `${hash}\n`);
  } else {
    console.log('==> sources unchanged, skipping build');
  }
  const child = spawn(bin, binArgs(process.argv.slice(2)), { stdio: 'inherit' });
  // Ctrl+C reaches HomeBase through the shared console; this process only waits for it.
  for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => {});
  child.on('exit', (code) => process.exit(code ?? 1));
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) main();
