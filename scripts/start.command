#!/bin/sh
# Double-click on macOS. Runs start.sh from this folder.
cd "$(dirname "$0")" || exit 1
exec sh ./start.sh "$@"
