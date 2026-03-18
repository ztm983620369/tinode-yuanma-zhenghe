#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_FILE="${ROOT_DIR}/deploy/docker-compose.yml"

export DOCKER_HOST="${DOCKER_HOST:-unix:///tmp/docker.sock}"
export PB_HTTP_PORT="${PB_HTTP_PORT:-8090}"
export TINODE_HTTP_PORT="${TINODE_HTTP_PORT:-6060}"

if [[ -z "${TINODE_REST_KEY:-}" ]]; then
  # URL-safe random key for query param usage.
  TINODE_REST_KEY="$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')"
  export TINODE_REST_KEY
fi

echo "[e2e] Using DOCKER_HOST=${DOCKER_HOST}"
echo "[e2e] Using TINODE_REST_KEY(length=${#TINODE_REST_KEY})"

echo "[e2e] docker compose up..."
docker compose -f "${COMPOSE_FILE}" up -d --build

PB_URL="http://127.0.0.1:${PB_HTTP_PORT}"
TINODE_URL="http://127.0.0.1:${TINODE_HTTP_PORT}"

wait_http() {
  local url="$1"
  local name="$2"
  for _ in $(seq 1 60); do
    if curl -fsS "$url" >/dev/null 2>&1; then
      echo "[e2e] ${name} ready"
      return 0
    fi
    sleep 1
  done
  echo "[e2e] ERROR: ${name} not ready: ${url}" >&2
  return 1
}

wait_http "${PB_URL}/api/health" "PocketBase"
wait_http "${TINODE_URL}/" "Tinode"

echo "[e2e] Creating PocketBase superuser..."
SU_EMAIL="${SU_EMAIL:-admin@example.com}"
SU_PASS="${SU_PASS:-AdminPass1234567890}"
docker compose -f "${COMPOSE_FILE}" exec -T pb /pb/pb-tinode superuser upsert "${SU_EMAIL}" "${SU_PASS}" >/dev/null

echo "[e2e] Authenticating superuser..."
SU_TOKEN="$(
  curl -fsS "${PB_URL}/api/collections/_superusers/auth-with-password" \
    -H "Content-Type: application/json" \
    -d "{\"identity\":\"${SU_EMAIL}\",\"password\":\"${SU_PASS}\"}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'
)"

echo "[e2e] Ensuring auth collection \"users\" exists..."
if ! curl -fsS "${PB_URL}/api/collections/users" -H "Authorization: ${SU_TOKEN}" >/dev/null 2>&1; then
  curl -fsS "${PB_URL}/api/collections" \
    -H "Authorization: ${SU_TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"type":"auth","name":"users"}' >/dev/null
fi

echo "[e2e] Creating test user..."
USER_EMAIL="${USER_EMAIL:-u1@example.com}"
USER_PASS="${USER_PASS:-UserPass1234567890}"

set +e
CREATE_HTTP_CODE="$(
  curl -sS -o /tmp/pb_create_user.json -w '%{http_code}' "${PB_URL}/api/collections/users/records" \
    -H "Authorization: ${SU_TOKEN}" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${USER_EMAIL}\",\"password\":\"${USER_PASS}\",\"passwordConfirm\":\"${USER_PASS}\"}"
)"
set -e

if [[ "${CREATE_HTTP_CODE}" != "200" && "${CREATE_HTTP_CODE}" != "400" ]]; then
  echo "[e2e] ERROR: user create failed (http ${CREATE_HTTP_CODE}):" >&2
  cat /tmp/pb_create_user.json >&2 || true
  exit 1
fi

echo "[e2e] Authenticating test user..."
PB_JWT="$(
  curl -fsS "${PB_URL}/api/collections/users/auth-with-password" \
    -H "Content-Type: application/json" \
    -d "{\"identity\":\"${USER_EMAIL}\",\"password\":\"${USER_PASS}\"}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'
)"

PB_JWT_B64="$(
  printf %s "${PB_JWT}" |
    python3 -c 'import base64,sys; print(base64.b64encode(sys.stdin.buffer.read()).decode("ascii"))'
)"

TINODE_API_KEY="${TINODE_API_KEY:-AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K}"

lp_new_session() {
  curl -fsS -X POST "${TINODE_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["sid"])'
}

lp_send() {
  local sid="$1"
  local payload="$2"
  curl -fsS -X POST "${TINODE_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}&sid=${sid}" \
    -H "Content-Type: application/json" \
    --data-binary "${payload}" >/dev/null
}

lp_recv_json() {
  local sid="$1"
  local resp=""
  for _ in $(seq 1 30); do
    resp="$(curl -fsS "${TINODE_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}&sid=${sid}" || true)"
    if [[ -n "${resp}" ]]; then
      if echo "${resp}" | python3 -c 'import json,sys; json.load(sys.stdin)' >/dev/null 2>&1; then
        printf %s "${resp}"
        return 0
      fi
    fi
    sleep 0.2
  done
  echo "[e2e] ERROR: timed out waiting for Tinode response (sid=${sid})" >&2
  return 1
}

tinode_hi() {
  local sid="$1"
  lp_send "${sid}" '{"hi":{"id":"1","ver":"0.25","ua":"pb-tinode-e2e","lang":"EN"}}'
  lp_recv_json "${sid}" >/dev/null
}

tinode_login() {
  local sid="$1"
  local scheme="$2"
  local secret_b64="$3"
  lp_send "${sid}" "{\"login\":{\"id\":\"2\",\"scheme\":\"${scheme}\",\"secret\":\"${secret_b64}\"}}"
  lp_recv_json "${sid}"
}

echo "[e2e] Tinode login with PocketBase JWT (scheme=pb)..."
SID1="$(lp_new_session)"
tinode_hi "${SID1}"
LOGIN1="$(tinode_login "${SID1}" "pb" "${PB_JWT_B64}")"

TINODE_UID1="$(echo "${LOGIN1}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"
TINODE_TOKEN_B64="$(echo "${LOGIN1}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["token"])')"
echo "[e2e] Tinode uid: ${TINODE_UID1}"

echo "[e2e] Tinode second session login with same PB JWT (must return same uid)..."
SID2="$(lp_new_session)"
tinode_hi "${SID2}"
LOGIN2="$(tinode_login "${SID2}" "pb" "${PB_JWT_B64}")"
TINODE_UID2="$(echo "${LOGIN2}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"

if [[ "${TINODE_UID1}" != "${TINODE_UID2}" ]]; then
  echo "[e2e] ERROR: uid mismatch: ${TINODE_UID1} vs ${TINODE_UID2}" >&2
  exit 1
fi

echo "[e2e] Tinode session token login (scheme=token)..."
SID3="$(lp_new_session)"
tinode_hi "${SID3}"
LOGIN3="$(tinode_login "${SID3}" "token" "${TINODE_TOKEN_B64}")"
TINODE_UID3="$(echo "${LOGIN3}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"

if [[ "${TINODE_UID1}" != "${TINODE_UID3}" ]]; then
  echo "[e2e] ERROR: token login uid mismatch: ${TINODE_UID1} vs ${TINODE_UID3}" >&2
  exit 1
fi

echo "[e2e] Verifying /_tinode is not exposed on public PocketBase port..."
STATUS_CODE="$(curl -s -o /dev/null -w '%{http_code}' "${PB_URL}/_tinode/auth")"
if [[ "${STATUS_CODE}" != "404" ]]; then
  echo "[e2e] ERROR: expected 404 for /_tinode/auth, got ${STATUS_CODE}" >&2
  exit 1
fi

echo "[e2e] OK"
