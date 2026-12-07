// Regenerates the Go server interface and models from api/openapi.yaml.
import { spawnSync } from 'node:child_process';
import { resolve } from 'node:path';

const server = resolve(import.meta.dirname, '..', 'server');
const r = spawnSync(
  'go',
  ['tool', 'oapi-codegen', '-config', '../api/oapi-codegen.yaml', '../api/openapi.yaml'],
  { cwd: server, stdio: 'inherit' },
);
process.exit(r.status ?? 1);
