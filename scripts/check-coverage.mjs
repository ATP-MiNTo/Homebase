// Coverage gate (TECH_SPEC 15): the pure packages must keep 90% line coverage.
import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { join, resolve } from 'node:path';

const THRESHOLD = 90;
const PURE = ['manifest', 'approval', 'update', 'proxyrules', 'hubrules'];
const server = resolve(import.meta.dirname, '..', 'server');
const pkgs = PURE.filter((p) => existsSync(join(server, 'internal', p))).map(
  (p) => `./internal/${p}`,
);

const race = process.argv.includes('--no-race') ? [] : ['-race'];
const r = spawnSync('go', ['test', ...race, '-cover', ...pkgs], { cwd: server, encoding: 'utf8' });
process.stdout.write(r.stdout);
process.stderr.write(r.stderr);
if (r.status !== 0) process.exit(r.status ?? 1);

let bad = 0;
for (const line of r.stdout.split('\n')) {
  const m = /^ok\s+(\S+).*coverage: ([\d.]+)% of statements/.exec(line);
  if (!m) continue;
  if (Number(m[2]) < THRESHOLD) {
    console.error(`coverage-check: ${m[1]} is at ${m[2]}%, below ${THRESHOLD}%`);
    bad += 1;
  }
}
if (bad > 0) process.exit(1);
console.log(`coverage-check ok: ${pkgs.length} package(s) at or above ${THRESHOLD}%`);
