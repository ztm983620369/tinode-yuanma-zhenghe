#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

if [[ -f "${SCRIPT_DIR}/env.sh" ]]; then
  # shellcheck disable=SC1091
  source "${SCRIPT_DIR}/env.sh"
fi

mkdir -p "${SCRIPT_DIR}/runtime"

export PB_DATA_DIR="${PB_DATA_DIR:-${SCRIPT_DIR}/runtime/pb_data}"
export TINODE_CONF="${TINODE_CONF:-${SCRIPT_DIR}/runtime/tinode.conf}"
export TINODE_DB_CONF="${TINODE_DB_CONF:-${SCRIPT_DIR}/runtime/tinode-db.conf}"

export PB_PID_FILE="${PB_PID_FILE:-${SCRIPT_DIR}/runtime/pocketbase.pid}"
export TINODE_PID_FILE="${TINODE_PID_FILE:-${SCRIPT_DIR}/runtime/tinode.pid}"

export PB_LOG="${PB_LOG:-${SCRIPT_DIR}/runtime/pocketbase.log}"
export TINODE_LOG="${TINODE_LOG:-${SCRIPT_DIR}/runtime/tinode.log}"

exec bash "${ROOT_DIR}/dev/start_public.sh"

