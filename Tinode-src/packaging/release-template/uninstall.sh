#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

bash "${ROOT_DIR}/stop.sh"
rm -f "${ROOT_DIR}/env.sh" "${ROOT_DIR}/tinode.pid"
rm -rf "${ROOT_DIR}/config" "${ROOT_DIR}/log" "${ROOT_DIR}/run" "${ROOT_DIR}/uploads"
