#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tail -n 100 "${ROOT_DIR}/log/tinode.out" 2>/dev/null || true
