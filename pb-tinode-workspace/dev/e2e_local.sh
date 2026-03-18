#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

export GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}"

PB_HTTP_ADDR="${PB_HTTP_ADDR:-0.0.0.0:8090}"
PB_PUBLIC_URL="${PB_PUBLIC_URL:-http://127.0.0.1:8090}"
PB_LOCAL_URL="${PB_LOCAL_URL:-http://127.0.0.1:${PB_HTTP_ADDR##*:}}"
TINODE_HTTP_ADDR="${TINODE_HTTP_ADDR:-0.0.0.0:6060}"
TINODE_PUBLIC_URL="${TINODE_PUBLIC_URL:-http://127.0.0.1:6060}"
TINODE_GRPC_ADDR="${TINODE_GRPC_ADDR:-:16060}"

MYSQL_HOST="${MYSQL_HOST:-127.0.0.1}"
MYSQL_PORT="${MYSQL_PORT:-3306}"
MYSQL_DB="${MYSQL_DB:-tinode_pb_e2e}"
MYSQL_USER="${MYSQL_USER:-tinode_e2e}"
MYSQL_PASS="${MYSQL_PASS:-tinode_e2e}"
MYSQL_ADMIN_USER="${MYSQL_ADMIN_USER:-tinode_admin_e2e}"
MYSQL_ADMIN_PASS="${MYSQL_ADMIN_PASS:-tinode_admin_e2e}"

PB_DATA_DIR="${PB_DATA_DIR:-/tmp/pb_tinode_e2e_pb_data}"
TINODE_CONF="${TINODE_CONF:-/tmp/tinode_pb_e2e.conf}"
TINODE_DB_CONF="${TINODE_DB_CONF:-/tmp/tinode_db_pb_e2e.conf}"

TINODE_API_KEY="${TINODE_API_KEY:-AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K}"

SU_EMAIL="${SU_EMAIL:-admin@example.com}"
SU_PASS="${SU_PASS:-AdminPass1234567890}"

USER_EMAIL="${USER_EMAIL:-u1@example.com}"
USER_PASS="${USER_PASS:-UserPass1234567890}"

if [[ -z "${TINODE_REST_KEY:-}" ]]; then
  TINODE_REST_KEY="$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')"
  export TINODE_REST_KEY
fi

export TINODE_REST_ALLOWED_IPS="${TINODE_REST_ALLOWED_IPS:-127.0.0.1,::1}"
export TINODE_ALLOWED_AUTH_COLLECTIONS="${TINODE_ALLOWED_AUTH_COLLECTIONS:-users}"
export TINODE_GRPC_ADDR
export TINODE_TRANSPORT="${TINODE_TRANSPORT:-}"

echo "[e2e] PB_HTTP_ADDR=${PB_HTTP_ADDR}"
echo "[e2e] PB_PUBLIC_URL=${PB_PUBLIC_URL}"
echo "[e2e] TINODE_HTTP_ADDR=${TINODE_HTTP_ADDR}"
echo "[e2e] TINODE_PUBLIC_URL=${TINODE_PUBLIC_URL}"
echo "[e2e] TINODE_GRPC_ADDR=${TINODE_GRPC_ADDR}"
echo "[e2e] TINODE_TRANSPORT=${TINODE_TRANSPORT}"
echo "[e2e] MYSQL=${MYSQL_HOST}:${MYSQL_PORT}/${MYSQL_DB} user=${MYSQL_USER}"
echo "[e2e] PB_DATA_DIR=${PB_DATA_DIR}"
echo "[e2e] TINODE_REST_KEY(length=${#TINODE_REST_KEY})"

cleanup() {
  set +e
  if [[ -n "${PB_PID:-}" ]]; then
    kill "${PB_PID}" 2>/dev/null || true
  fi
  if [[ -n "${TINODE_PID:-}" ]]; then
    kill "${TINODE_PID}" 2>/dev/null || true
  fi
}
trap cleanup EXIT

echo "[e2e] Building PocketBase gateway (pb-tinode)..."
PB_BIN="/tmp/pb-tinode"
(
  cd "${ROOT_DIR}/pb-tinode"
  go build -o "${PB_BIN}" .
)

echo "[e2e] Building Tinode tools (mysql tag)..."
TINODE_DB_BIN="/tmp/tinode-db"
TINODE_SRV_BIN="/tmp/tinode-server"
(
  cd "${ROOT_DIR}/tinode-chat/tinode-db"
  go build -tags mysql -o "${TINODE_DB_BIN}" .
)
(
  cd "${ROOT_DIR}/tinode-chat/server"
  go build -tags mysql -o "${TINODE_SRV_BIN}" .
)

echo "[e2e] Preparing MySQL database..."
mysql -uroot <<SQL
DROP DATABASE IF EXISTS ${MYSQL_DB};

CREATE USER IF NOT EXISTS '${MYSQL_ADMIN_USER}'@'localhost' IDENTIFIED BY '${MYSQL_ADMIN_PASS}';
CREATE USER IF NOT EXISTS '${MYSQL_ADMIN_USER}'@'127.0.0.1' IDENTIFIED BY '${MYSQL_ADMIN_PASS}';

GRANT CREATE, DROP ON *.* TO '${MYSQL_ADMIN_USER}'@'localhost';
GRANT CREATE, DROP ON *.* TO '${MYSQL_ADMIN_USER}'@'127.0.0.1';

GRANT ALL PRIVILEGES ON ${MYSQL_DB}.* TO '${MYSQL_ADMIN_USER}'@'localhost';
GRANT ALL PRIVILEGES ON ${MYSQL_DB}.* TO '${MYSQL_ADMIN_USER}'@'127.0.0.1';

CREATE USER IF NOT EXISTS '${MYSQL_USER}'@'localhost' IDENTIFIED BY '${MYSQL_PASS}';
CREATE USER IF NOT EXISTS '${MYSQL_USER}'@'127.0.0.1' IDENTIFIED BY '${MYSQL_PASS}';
GRANT ALL PRIVILEGES ON ${MYSQL_DB}.* TO '${MYSQL_USER}'@'localhost';
GRANT ALL PRIVILEGES ON ${MYSQL_DB}.* TO '${MYSQL_USER}'@'127.0.0.1';
FLUSH PRIVILEGES;
SQL

MYSQL_DSN="${MYSQL_USER}:${MYSQL_PASS}@tcp(${MYSQL_HOST}:${MYSQL_PORT})/${MYSQL_DB}?parseTime=true&collation=utf8mb4_0900_ai_ci"
MYSQL_ADMIN_DSN="${MYSQL_ADMIN_USER}:${MYSQL_ADMIN_PASS}@tcp(${MYSQL_HOST}:${MYSQL_PORT})/${MYSQL_DB}?parseTime=true&collation=utf8mb4_0900_ai_ci"

cat > "${TINODE_DB_CONF}" <<EOF
{
  "p2p_delete_enabled": true,
  "store_config": {
    "uid_key": "la6YsO+bNX/+XIkOqc5Svw==",
    "max_results": 1024,
    "use_adapter": "mysql",
    "adapters": {
      "mysql": {
        "database": "${MYSQL_DB}",
        "dsn": "${MYSQL_ADMIN_DSN}"
      }
    }
  }
}
EOF

echo "[e2e] Initializing Tinode DB schema..."
"${TINODE_DB_BIN}" --reset=true --config="${TINODE_DB_CONF}" >/tmp/tinode-db-init.log 2>&1

PB_REST_AUTH_URL="${PB_LOCAL_URL}/_tinode/?key=${TINODE_REST_KEY}"

cat > "${TINODE_CONF}" <<EOF
{
  "listen": "${TINODE_HTTP_ADDR}",
  "api_path": "/",
  "cache_control": 39600,
  "static_mount": "/",
  "grpc_listen": "${TINODE_GRPC_ADDR}",
  "grpc_keepalive_enabled": true,
  "api_key_salt": "T713/rYYgW7g4m3vG6zGRh7+FM1t0T8j13koXScOAj4=",

  "max_message_size": 131072,
  "max_subscriber_count": 128,
  "max_tag_count": 16,

  "permanent_accounts": true,

  "expvar": "-",
  "use_x_forwarded_for": false,

  "auth_config": {
    "logical_names": ["pb:rest", "rest:", "basic:", "anon:"],

    "rest": {
      "server_url": "${PB_REST_AUTH_URL}",
      "allow_new_accounts": true,
      "use_separate_endpoints": true
    },

    "token": {
      "expire_in": 1209600,
      "serial_num": 1,
      "key": "wfaY2RgF2S1OQI/ZlK+LSrp1KB2jwAdGAIHQ7JZn+Kc="
    }
  },

  "store_config": {
    "uid_key": "la6YsO+bNX/+XIkOqc5Svw==",
    "max_results": 1024,
    "use_adapter": "mysql",
    "adapters": {
      "mysql": {
        "database": "${MYSQL_DB}",
        "dsn": "${MYSQL_DSN}",
        "max_open_conns": 16,
        "max_idle_conns": 16,
        "conn_max_lifetime": 60,
        "sql_timeout": 10
      }
    }
  },

  "acc_validation": {
    "email": {
      "add_to_tags": true,
      "required": [],
      "config": {}
    }
  },

  "acc_gc_config": {
    "enabled": false,
    "gc_period": 3600,
    "gc_block_size": 10,
    "gc_min_account_age": 48
  },

  "push": []
}
EOF

echo "[e2e] Preparing PocketBase data dir..."
rm -rf "${PB_DATA_DIR}"
mkdir -p "${PB_DATA_DIR}"

echo "[e2e] Creating PocketBase superuser..."
"${PB_BIN}" --dir "${PB_DATA_DIR}" superuser upsert "${SU_EMAIL}" "${SU_PASS}" >/tmp/pb-superuser.log 2>&1

echo "[e2e] Starting PocketBase..."
(
  export TINODE_REST_KEY
  export TINODE_REST_ALLOWED_IPS
  export TINODE_ALLOWED_AUTH_COLLECTIONS
  nohup "${PB_BIN}" --dir "${PB_DATA_DIR}" serve --http "${PB_HTTP_ADDR}" >/tmp/pb.log 2>&1 &
  PB_PID=$!
  echo "${PB_PID}" >/tmp/pb.pid
)
PB_PID="$(cat /tmp/pb.pid)"

echo "[e2e] Starting Tinode..."
(
  nohup "${TINODE_SRV_BIN}" --config "${TINODE_CONF}" --static_data - >/tmp/tinode.log 2>&1 &
  TINODE_PID=$!
  echo "${TINODE_PID}" >/tmp/tinode.pid
)
TINODE_PID="$(cat /tmp/tinode.pid)"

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

wait_http "${PB_PUBLIC_URL}/api/health" "PocketBase"

echo "[e2e] Waiting for Tinode longpoll..."
TINODE_READY=0
for _ in $(seq 1 60); do
  if curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" >/dev/null 2>&1; then
    echo "[e2e] Tinode ready"
    TINODE_READY=1
    break
  fi
  sleep 1
done
if [[ "${TINODE_READY}" != "1" ]]; then
  echo "[e2e] ERROR: Tinode not ready: ${TINODE_PUBLIC_URL}" >&2
  exit 1
fi

echo "[e2e] Tinode LP new session..."
SID="$(
  curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["sid"])'
)"

lp_send() {
  local sid="$1"
  local payload="$2"
  curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}&sid=${sid}" \
    -H "Content-Type: application/json" \
    --data-binary "${payload}" >/dev/null
}

lp_recv_json() {
  local sid="$1"
  local resp=""
  for _ in $(seq 1 50); do
    resp="$(curl -fsS "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}&sid=${sid}" || true)"
    if [[ -n "${resp}" ]] && echo "${resp}" | python3 -c 'import json,sys; json.load(sys.stdin)' >/dev/null 2>&1; then
      printf %s "${resp}"
      return 0
    fi
    sleep 0.2
  done
  echo "[e2e] ERROR: timed out waiting for Tinode response (sid=${sid})" >&2
  return 1
}

echo "[e2e] Tinode hi..."
lp_send "${SID}" '{"hi":{"id":"1","ver":"0.25","ua":"pb-tinode-e2e","lang":"EN"}}'
lp_recv_json "${SID}" >/dev/null

echo "[e2e] Authenticating PocketBase superuser..."
SU_TOKEN="$(
  curl -fsS "${PB_PUBLIC_URL}/api/collections/_superusers/auth-with-password" \
    -H "Content-Type: application/json" \
    -d "{\"identity\":\"${SU_EMAIL}\",\"password\":\"${SU_PASS}\"}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'
)"

echo "[e2e] Creating/patching PocketBase auth collection \"users\"..."
if ! curl -fsS "${PB_PUBLIC_URL}/api/collections/users" -H "Authorization: ${SU_TOKEN}" >/dev/null 2>&1; then
  curl -fsS "${PB_PUBLIC_URL}/api/collections" \
    -H "Authorization: ${SU_TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"type":"auth","name":"users"}' >/dev/null
fi

# Allow public signup by setting createRule to empty string (non-nil).
curl -fsS "${PB_PUBLIC_URL}/api/collections/users" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -X PATCH \
  -d '{"createRule":""}' >/dev/null

echo "[e2e] PocketBase signup (public create record)..."
set +e
CREATE_HTTP_CODE="$(
  curl -sS -o /tmp/pb_signup.json -w '%{http_code}' "${PB_PUBLIC_URL}/api/collections/users/records" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${USER_EMAIL}\",\"password\":\"${USER_PASS}\",\"passwordConfirm\":\"${USER_PASS}\"}"
)"
set -e

if [[ "${CREATE_HTTP_CODE}" != "200" && "${CREATE_HTTP_CODE}" != "400" ]]; then
  echo "[e2e] ERROR: signup failed (http ${CREATE_HTTP_CODE}):" >&2
  cat /tmp/pb_signup.json >&2 || true
  exit 1
fi

echo "[e2e] PocketBase user auth..."
PB_AUTH_JSON="$(
  curl -fsS "${PB_PUBLIC_URL}/api/collections/users/auth-with-password" \
    -H "Content-Type: application/json" \
    -d "{\"identity\":\"${USER_EMAIL}\",\"password\":\"${USER_PASS}\"}"
)"
PB_JWT="$(echo "${PB_AUTH_JSON}" | python3 -c 'import json,sys; print(json.loads(sys.stdin.read())["token"])')"
PB_USER_ID="$(echo "${PB_AUTH_JSON}" | python3 -c 'import json,sys; print(json.loads(sys.stdin.read())["record"]["id"])')"

PB_JWT_B64="$(
  printf %s "${PB_JWT}" |
    python3 -c 'import base64,sys; print(base64.b64encode(sys.stdin.buffer.read()).decode("ascii"))'
)"

echo "[e2e] Tinode login with PB JWT (scheme=pb)..."
lp_send "${SID}" "{\"login\":{\"id\":\"2\",\"scheme\":\"pb\",\"secret\":\"${PB_JWT_B64}\"}}"
LOGIN1="$(lp_recv_json "${SID}")"

TINODE_UID1="$(echo "${LOGIN1}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"
TINODE_TOKEN_B64="$(echo "${LOGIN1}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["token"])')"
echo "[e2e] Tinode uid: ${TINODE_UID1}"

echo "[e2e] Tinode second session login with same PB JWT..."
SID2="$(
  curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["sid"])'
)"
lp_send "${SID2}" '{"hi":{"id":"1","ver":"0.25","ua":"pb-tinode-e2e","lang":"EN"}}'
lp_recv_json "${SID2}" >/dev/null
lp_send "${SID2}" "{\"login\":{\"id\":\"2\",\"scheme\":\"pb\",\"secret\":\"${PB_JWT_B64}\"}}"
LOGIN2="$(lp_recv_json "${SID2}")"
TINODE_UID2="$(echo "${LOGIN2}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"

if [[ "${TINODE_UID1}" != "${TINODE_UID2}" ]]; then
  echo "[e2e] ERROR: uid mismatch: ${TINODE_UID1} vs ${TINODE_UID2}" >&2
  exit 1
fi

echo "[e2e] Tinode token login (scheme=token)..."
SID3="$(
  curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["sid"])'
)"
lp_send "${SID3}" '{"hi":{"id":"1","ver":"0.25","ua":"pb-tinode-e2e","lang":"EN"}}'
lp_recv_json "${SID3}" >/dev/null
lp_send "${SID3}" "{\"login\":{\"id\":\"2\",\"scheme\":\"token\",\"secret\":\"${TINODE_TOKEN_B64}\"}}"
LOGIN3="$(lp_recv_json "${SID3}")"
TINODE_UID3="$(echo "${LOGIN3}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["user"])')"

if [[ "${TINODE_UID1}" != "${TINODE_UID3}" ]]; then
  echo "[e2e] ERROR: token uid mismatch: ${TINODE_UID1} vs ${TINODE_UID3}" >&2
  exit 1
fi

echo "[e2e] Creating puppet topic (tinode_topics) in PocketBase..."
TOPIC_JSON="$(
  curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_topics/records" \
    -H "Authorization: ${SU_TOKEN}" \
    -H "Content-Type: application/json" \
    -d "{\"kind\":\"grp\",\"name\":\"Puppet E2E\",\"owner\":\"${PB_USER_ID}\",\"defacs\":\"JRWPS\"}"
)"
TOPIC_REC_ID="$(echo "${TOPIC_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
TOPIC_ID="$(echo "${TOPIC_JSON}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["topic_id"])')"
echo "[e2e] Puppet topic_id: ${TOPIC_ID}"

echo "[e2e] Creating puppet member (tinode_members) in PocketBase..."
curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_members/records" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"topic\":\"${TOPIC_REC_ID}\",\"user\":\"${PB_USER_ID}\",\"role\":\"member\",\"given_mode\":\"JRWPS\"}" >/dev/null

echo "[e2e] Tinode sub puppet topic..."
lp_send "${SID}" "{\"sub\":{\"id\":\"4\",\"topic\":\"${TOPIC_ID}\"}}"
SUBRESP="$(lp_recv_json "${SID}")"
SUBCODE="$(echo "${SUBRESP}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["code"])')"
if [[ "${SUBCODE}" != "200" ]]; then
  echo "[e2e] ERROR: Tinode sub failed: ${SUBRESP}" >&2
  exit 1
fi

echo "[e2e] Creating tinode_messages record in PocketBase..."
curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_messages/records" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"topic\":\"${TOPIC_REC_ID}\",\"content\":{\"txt\":\"hello from pb e2e\"},\"head\":{\"auto\":true}}" >/dev/null

DATARESP="$(lp_recv_json "${SID}")"
DATATOPIC="$(echo "${DATARESP}" | python3 -c 'import json,sys; data=json.load(sys.stdin).get("data") or {}; print(data.get("topic",""))')"
if [[ "${DATATOPIC}" != "${TOPIC_ID}" ]]; then
  echo "[e2e] ERROR: expected data on ${TOPIC_ID}, got: ${DATARESP}" >&2
  exit 1
fi

echo "[e2e] Suspending user through tinode_user_controls..."
curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_user_controls/records" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"user\":\"${PB_USER_ID}\",\"desired_state\":\"susp\"}" >/dev/null

echo "[e2e] Suspended user should no longer login to Tinode..."
SID4="$(
  curl -fsS -X POST "${TINODE_PUBLIC_URL}/v0/channels/lp?apikey=${TINODE_API_KEY}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["params"]["sid"])'
)"
lp_send "${SID4}" '{"hi":{"id":"1","ver":"0.25","ua":"pb-tinode-e2e","lang":"EN"}}'
lp_recv_json "${SID4}" >/dev/null
lp_send "${SID4}" "{\"login\":{\"id\":\"2\",\"scheme\":\"pb\",\"secret\":\"${PB_JWT_B64}\"}}"
LOGIN4="$(lp_recv_json "${SID4}")"
LOGIN4_CODE="$(echo "${LOGIN4}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["ctrl"]["code"])')"
if [[ "${LOGIN4_CODE}" == "200" ]]; then
  echo "[e2e] ERROR: suspended user unexpectedly logged in: ${LOGIN4}" >&2
  exit 1
fi

echo "[e2e] Restoring user through tinode_user_controls..."
CONTROL_ID="$(
  curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_user_controls/records?filter=user=%22${PB_USER_ID}%22" \
    -H "Authorization: ${SU_TOKEN}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["items"][0]["id"])'
)"
curl -fsS "${PB_PUBLIC_URL}/api/collections/tinode_user_controls/records/${CONTROL_ID}" \
  -X PATCH \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{"desired_state":"ok"}' >/dev/null

echo "[e2e] Suspending/restoring user through batch API..."
curl -fsS "${PB_PUBLIC_URL}/api/tinode/users/state" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"desired_state\":\"susp\",\"user_ids\":[\"${PB_USER_ID}\"],\"notes\":\"batch suspend\"}" >/dev/null
curl -fsS "${PB_PUBLIC_URL}/api/tinode/users/state" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"desired_state\":\"ok\",\"user_ids\":[\"${PB_USER_ID}\"],\"notes\":\"batch restore\"}" >/dev/null

echo "[e2e] Creating topic via /api/tinode/topics (control-plane)..."
API_TOPIC_ID="$(
  curl -fsS "${PB_PUBLIC_URL}/api/tinode/topics" \
    -H "Authorization: ${SU_TOKEN}" \
    -H "Content-Type: application/json" \
    -d "{\"kind\":\"grp\",\"public\":{\"fn\":\"API E2E\"},\"defacs\":{\"auth\":\"JRWPS\",\"anon\":\"N\"},\"tags\":[\"e2e\"]}" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["topic"])'
)"
if [[ -z "${API_TOPIC_ID}" ]]; then
  echo "[e2e] ERROR: missing api-created topic id" >&2
  exit 1
fi

echo "[e2e] Granting membership via /api/tinode/topics/{topic}/members..."
curl -fsS "${PB_PUBLIC_URL}/api/tinode/topics/${API_TOPIC_ID}/members" \
  -X PUT \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"pb_collection\":\"users\",\"pb_record_id\":\"${PB_USER_ID}\",\"mode\":\"JRWPS\"}" >/dev/null

echo "[e2e] Listing members via /api/tinode/topics/{topic}/members..."
MEMBERS_JSON="$(
  curl -fsS "${PB_PUBLIC_URL}/api/tinode/topics/${API_TOPIC_ID}/members?limit=1024" \
    -H "Authorization: ${SU_TOKEN}"
)"
HAS_MEMBER="$(
  echo "${MEMBERS_JSON}" | python3 -c 'import json,sys; d=json.load(sys.stdin); subs=d.get("subs") or []; uid=sys.argv[1]; print("1" if any((s.get("user") == uid or s.get("user")==uid[3:]) for s in subs) else "0")' "${TINODE_UID1}"
)"
if [[ "${HAS_MEMBER}" != "1" ]]; then
  echo "[e2e] ERROR: member not found in api member list: ${MEMBERS_JSON}" >&2
  exit 1
fi

echo "[e2e] Kicking user via /api/tinode/users/kick (expect ctrl 205)..."
curl -fsS "${PB_PUBLIC_URL}/api/tinode/users/kick" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"user_ids\":[\"${PB_USER_ID}\"]}" >/dev/null

KICK_NOTIFY="$(lp_recv_json "${SID}")"
KICK_OK="$(
  echo "${KICK_NOTIFY}" | python3 -c 'import json,sys; d=json.load(sys.stdin); msgs=d if isinstance(d,list) else [d]; ok=any(m.get("ctrl",{}).get("code")==205 for m in msgs); print("1" if ok else "0")'
)"
if [[ "${KICK_OK}" != "1" ]]; then
  echo "[e2e] ERROR: expected ctrl 205 eviction after kick, got: ${KICK_NOTIFY}" >&2
  exit 1
fi

echo "[e2e] Deleting api-created topic via /api/tinode/topics/delete..."
curl -fsS "${PB_PUBLIC_URL}/api/tinode/topics/delete" \
  -H "Authorization: ${SU_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "{\"topic_refs\":[\"${API_TOPIC_ID}\"]}" >/dev/null

echo "[e2e] Verifying PocketBase denies direct access to /_tinode without key..."
STATUS_CODE="$(
  curl -sS -o /tmp/pb_tinode_probe.json -w '%{http_code}' \
    -X POST "${PB_PUBLIC_URL}/_tinode/auth" \
    -H "Content-Type: application/json" \
    -d '{}' || true
)"
PROBE_ERR="$(python3 -c 'import json; print((json.load(open("/tmp/pb_tinode_probe.json")) or {}).get("err",""))' 2>/dev/null || true)"
echo "[e2e] POST /_tinode/auth http=${STATUS_CODE} err=${PROBE_ERR} (expected 200 + err=denied)"
if [[ "${STATUS_CODE}" != "200" || "${PROBE_ERR}" != "denied" ]]; then
  echo "[e2e] ERROR: unexpected /_tinode/auth probe response:" >&2
  cat /tmp/pb_tinode_probe.json >&2 || true
  exit 1
fi

echo "[e2e] OK"
