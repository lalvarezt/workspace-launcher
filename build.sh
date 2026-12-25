#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "$0")"
export PATH="$PATH:$HOME/.blood/bin"
if ! command -v blood >/dev/null; then
  echo 'Install Blood first (see README.md).' >&2
  exit 1
fi

if (( $# == 0 )); then
  exec blood build -o workspace-launcher
fi
if [[ $# != 1 || $1 != macos-x64 ]]; then
  echo 'Usage: ./build.sh [macos-x64]' >&2
  exit 2
fi

# Full LTO resolves references between Blood modules before Mach-O assembly.
exec blood build --target macos-x64 --lto full -o workspace-launcher
