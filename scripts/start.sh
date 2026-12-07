#!/bin/sh
# Starts HomeBase on macOS and Linux: needs Node, then builds when the source changed and runs.
cd "$(dirname "$0")/.." || exit 1
if ! command -v node >/dev/null 2>&1; then
  echo "HomeBase: Node 22 or newer is needed. See https://nodejs.org/" >&2
  exit 1
fi
exec node scripts/start.mjs "$@"
