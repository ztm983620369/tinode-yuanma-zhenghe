#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ ! -f "${ROOT_DIR}/env.sh" ]; then
  echo "env.sh not found, run install.sh first"
  exit 0
fi

. "${ROOT_DIR}/env.sh"

http_port="$(printf '%s' "${TINODE_LISTEN}" | awk -F: '{print $NF}')"
grpc_port="$(printf '%s' "${TINODE_GRPC_LISTEN}" | awk -F: '{print $NF}')"

if [ -f "${ROOT_DIR}/tinode.pid" ] && kill -0 "$(cat "${ROOT_DIR}/tinode.pid")" 2>/dev/null; then
  echo "tinode: running pid=$(cat "${ROOT_DIR}/tinode.pid")"
else
  echo "tinode: stopped"
fi

ss -ltn "( sport = :${http_port} or sport = :${grpc_port} )"
