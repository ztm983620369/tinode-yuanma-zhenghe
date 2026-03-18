#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ -f "${ROOT_DIR}/tinode.pid" ] && kill -0 "$(cat "${ROOT_DIR}/tinode.pid")" 2>/dev/null; then
  pid="$(cat "${ROOT_DIR}/tinode.pid")"
  kill "${pid}"
  for _ in $(seq 1 20); do
    if ! kill -0 "${pid}" 2>/dev/null; then
      break
    fi
    sleep 1
  done
  if kill -0 "${pid}" 2>/dev/null; then
    kill -9 "${pid}" || true
  fi
  rm -f "${ROOT_DIR}/tinode.pid"
fi
