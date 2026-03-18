#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_ROOT="${ROOT_DIR}/tests/workdir"
VERSION="${1:-${VERSION:-v1.0.0}}"
ARCHIVE_PATH="${ROOT_DIR}/dist/tinode-box-linux-amd64-${VERSION}.tar.gz"
MYSQL_CLIENT="${MYSQL_CLIENT:-/root/tinode-runtime/vendor/mysql/bin/mysql}"
MYSQL_DSN_BASE="${MYSQL_DSN_BASE:-root:bjJYJdgWbC4hOlq7BEuqsGKrzuh2SUe7@tcp(127.0.0.1:13307)}"

bash "${ROOT_DIR}/scripts/build_release.sh" "${VERSION}"

rm -rf "${WORK_ROOT}"
mkdir -p "${WORK_ROOT}"

run_case() {
  local case_name="$1"
  local http_port="$2"
  local grpc_port="$3"
  local db_name="$4"
  local case_dir="${WORK_ROOT}/${case_name}"
  local dsn="${MYSQL_DSN_BASE}/${db_name}?parseTime=true&collation=utf8mb4_0900_ai_ci"

  mkdir -p "${case_dir}"
  tar xzf "${ARCHIVE_PATH}" -C "${case_dir}"
  local extracted_dir="${case_dir}/tinode-box-linux-amd64-${VERSION}"

  bash "${extracted_dir}/install.sh" \
    --mysql-dsn "${dsn}" \
    --public-url "http://127.0.0.1:${http_port}" \
    --listen ":${http_port}" \
    --grpc-listen ":${grpc_port}" \
    --force

  curl -fsS "http://127.0.0.1:${http_port}/" >/dev/null

  "${MYSQL_CLIENT}" -h 127.0.0.1 -P 13307 -uroot \
    '--password=bjJYJdgWbC4hOlq7BEuqsGKrzuh2SUe7' \
    -e "SHOW TABLES IN \`${db_name}\`;" >/dev/null

  bash "${extracted_dir}/stop.sh"
  bash "${extracted_dir}/uninstall.sh"

  "${MYSQL_CLIENT}" -h 127.0.0.1 -P 13307 -uroot \
    '--password=bjJYJdgWbC4hOlq7BEuqsGKrzuh2SUe7' \
    -e "DROP DATABASE IF EXISTS \`${db_name}\`;" >/dev/null

  rm -rf "${case_dir}"
}

run_case "case1" "6160" "16160" "tinode_verify_case1"
run_case "case2" "6260" "16260" "tinode_verify_case2"

printf 'verify ok: %s\n' "${ARCHIVE_PATH}"
