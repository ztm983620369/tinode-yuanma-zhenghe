#!/usr/bin/env bash
set -euo pipefail

PB_PID_FILE="${PB_PID_FILE:-/tmp/pb_tinode_public.pid}"
TINODE_PID_FILE="${TINODE_PID_FILE:-/tmp/tinode_public.pid}"
PB_DATA_DIR="${PB_DATA_DIR:-/tmp/pb_tinode_public_pb_data}"
TINODE_CONF="${TINODE_CONF:-/tmp/tinode_public.conf}"
TINODE_STATIC_DIR="${TINODE_STATIC_DIR:-/root/pb-tinode-workspace/tinode-webapp}"

stop_pid() {
  local name="$1"
  local pid_file="$2"
  local process_pattern="${3:-}"

  if [[ ! -f "${pid_file}" ]]; then
    echo "[stop] ${name}: no pid file"
  else
    local pid
    pid="$(cat "${pid_file}" 2>/dev/null || true)"
    if [[ -n "${pid}" ]] && kill -0 "${pid}" 2>/dev/null; then
      kill "${pid}" 2>/dev/null || true
      echo "[stop] ${name}: stopped pid ${pid}"
    else
      echo "[stop] ${name}: pid not running"
    fi

    rm -f "${pid_file}"
  fi

  if [[ -n "${process_pattern}" ]]; then
    pkill -f "${process_pattern}" 2>/dev/null || true
  fi
}

stop_pid "PocketBase" "${PB_PID_FILE}" "/tmp/pb-tinode --dir ${PB_DATA_DIR} serve --http"
stop_pid "Tinode" "${TINODE_PID_FILE}" "/tmp/tinode-server --config ${TINODE_CONF} --static_data ${TINODE_STATIC_DIR}"
