#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ ! -f "${ROOT_DIR}/env.sh" ]; then
  echo "env.sh not found, run install.sh first" >&2
  exit 1
fi

. "${ROOT_DIR}/env.sh"

mkdir -p "${ROOT_DIR}/log" "${ROOT_DIR}/uploads" "${ROOT_DIR}/run"

"${ROOT_DIR}/bin/init-db" --config="${ROOT_DIR}/config/tinode-db.conf"

if [ -f "${ROOT_DIR}/tinode.pid" ] && kill -0 "$(cat "${ROOT_DIR}/tinode.pid")" 2>/dev/null; then
  echo "tinode already running with pid $(cat "${ROOT_DIR}/tinode.pid")"
  exit 0
fi

nohup "${ROOT_DIR}/bin/tinode" \
  -config="${ROOT_DIR}/config/tinode.conf" \
  -static_data="${ROOT_DIR}/static" \
  >"${ROOT_DIR}/log/tinode.out" 2>&1 &

echo $! > "${ROOT_DIR}/tinode.pid"
sleep 3

if ! kill -0 "$(cat "${ROOT_DIR}/tinode.pid")" 2>/dev/null; then
  echo "tinode failed to start" >&2
  tail -n 100 "${ROOT_DIR}/log/tinode.out" >&2 || true
  exit 1
fi

echo "tinode started with pid $(cat "${ROOT_DIR}/tinode.pid")"
