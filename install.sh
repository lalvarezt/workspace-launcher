#!/usr/bin/env bash
set -euo pipefail

bin_dir="${XDG_BIN_HOME:-$HOME/.local/bin}"
case "$*" in
  -h|--help)
    echo "Usage: ./install.sh [--bin-dir DIR]"
    exit 0 ;;
esac
if (( $# )); then
  if [[ $# != 2 || $1 != --bin-dir || -z ${2:-} ]]; then
    echo "Usage: ./install.sh [--bin-dir DIR]" >&2
    exit 2
  fi
  bin_dir=$2
fi

project=$(cd -- "$(dirname -- "$0")" && pwd)
"$project/build.sh"
mkdir -p -- "$bin_dir"
install -m 755 "$project/workspace-launcher" "$bin_dir/workspace-launcher"
ln -sfn workspace-launcher "$bin_dir/wl"
printf 'Installed workspace-launcher and wl in %s\n' "$bin_dir"
