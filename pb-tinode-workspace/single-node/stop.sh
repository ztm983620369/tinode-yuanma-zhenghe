#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

export PB_PID_FILE="${PB_PID_FILE:-${SCRIPT_DIR}/runtime/pocketbase.pid}"
export TINODE_PID_FILE="${TINODE_PID_FILE:-${SCRIPT_DIR}/runtime/tinode.pid}"

exec bash "${ROOT_DIR}/dev/stop_public.sh"

