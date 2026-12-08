// Regenerates the Go server interfaces and models from api/openapi.yaml (the browser API) and
// api/hub-openapi.yaml (the notification hub API).
import { spawnSync } from 'node:child_process';
import { resolve } from 'node:path';

const server = resolve(import.meta.dirname, '..', 'server');
for (const [config, spec] of [
  ['oapi-codegen.yaml', 'openapi.yaml'],
  ['hub-oapi-codegen.yaml', 'hub-openapi.yaml'],
]) {
  const r = spawnSync(
    'go',
    ['tool', 'oapi-codegen', '-config', `../api/${config}`, `../api/${spec}`],
    {
      cwd: server,
      stdio: 'inherit',
    },
  );
  if (r.status !== 0) process.exit(r.status ?? 1);
}
