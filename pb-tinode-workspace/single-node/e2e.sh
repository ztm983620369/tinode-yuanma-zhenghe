#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

if [[ -f "${SCRIPT_DIR}/env.sh" ]]; then
  # shellcheck disable=SC1091
  source "${SCRIPT_DIR}/env.sh"
fi

mkdir -p "${SCRIPT_DIR}/runtime"

export PB_DATA_DIR="${PB_DATA_DIR:-${SCRIPT_DIR}/runtime/e2e-pb-data}"
export TINODE_CONF="${TINODE_CONF:-${SCRIPT_DIR}/runtime/e2e-tinode.conf}"
export TINODE_DB_CONF="${TINODE_DB_CONF:-${SCRIPT_DIR}/runtime/e2e-tinode-db.conf}"

export PB_HTTP_ADDR="${PB_HTTP_ADDR:-0.0.0.0:8090}"
export PB_PUBLIC_URL="${PB_PUBLIC_URL:-http://127.0.0.1:8090}"
export TINODE_HTTP_ADDR="${TINODE_HTTP_ADDR:-0.0.0.0:6060}"
export TINODE_PUBLIC_URL="${TINODE_PUBLIC_URL:-http://127.0.0.1:6060}"

exec bash "${ROOT_DIR}/dev/e2e_local.sh"

