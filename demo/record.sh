#!/bin/sh
# Records the demo in Docker. Run ./build.sh first.
set -eu
cd "$(dirname "$0")/.."
case $(uname -m) in arm64 | aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
docker run --rm -v "$PWD:/src" -v "$PWD/dist/whynot-linux-$arch:/usr/local/bin/whynot:ro" \
  ghcr.io/charmbracelet/vhs /src/demo/demo.tape
