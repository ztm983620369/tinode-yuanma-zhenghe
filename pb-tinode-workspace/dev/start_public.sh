#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

export GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}"

PUBLIC_HOST="${PUBLIC_HOST:-119.45.226.7}"

PB_HTTP_ADDR="${PB_HTTP_ADDR:-0.0.0.0:8090}"
PB_PUBLIC_URL="${PB_PUBLIC_URL:-http://${PUBLIC_HOST}:8090}"
PB_LOCAL_URL="${PB_LOCAL_URL:-http://127.0.0.1:8090}"
TINODE_HTTP_ADDR="${TINODE_HTTP_ADDR:-0.0.0.0:6060}"
TINODE_PUBLIC_URL="${TINODE_PUBLIC_URL:-http://${PUBLIC_HOST}:6060}"
TINODE_LOCAL_URL="${TINODE_LOCAL_URL:-http://127.0.0.1:6060}"
TINODE_GRPC_ADDR="${TINODE_GRPC_ADDR:-:16060}"

MYSQL_HOST="${MYSQL_HOST:-127.0.0.1}"
MYSQL_PORT="${MYSQL_PORT:-3306}"
MYSQL_DB="${MYSQL_DB:-tinode_prod_pb}"
MYSQL_USER="${MYSQL_USER:-tinode_prod}"
MYSQL_PASS="${MYSQL_PASS:-tinode_prod}"
MYSQL_ADMIN_USER="${MYSQL_ADMIN_USER:-tinode_admin_prod}"
MYSQL_ADMIN_PASS="${MYSQL_ADMIN_PASS:-tinode_admin_prod}"

PB_DATA_DIR="${PB_DATA_DIR:-/tmp/pb_tinode_public_pb_data}"
TINODE_CONF="${TINODE_CONF:-/tmp/tinode_public.conf}"
TINODE_DB_CONF="${TINODE_DB_CONF:-/tmp/tinode_public_db.conf}"

PB_PID_FILE="${PB_PID_FILE:-/tmp/pb_tinode_public.pid}"
TINODE_PID_FILE="${TINODE_PID_FILE:-/tmp/tinode_public.pid}"

PB_LOG="${PB_LOG:-/tmp/pb_public.log}"
TINODE_LOG="${TINODE_LOG:-/tmp/tinode_public.log}"

SU_EMAIL="${SU_EMAIL:-admin@example.com}"
SU_PASS="${SU_PASS:-AdminPass1234567890}"

if [[ -z "${TINODE_REST_KEY:-}" ]]; then
  TINODE_REST_KEY="$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')"
  export TINODE_REST_KEY
fi

export TINODE_REST_ALLOWED_IPS="${TINODE_REST_ALLOWED_IPS:-127.0.0.1,::1}"
export TINODE_ALLOWED_AUTH_COLLECTIONS="${TINODE_ALLOWED_AUTH_COLLECTIONS:-users}"

PB_BIN="/tmp/pb-tinode"
TINODE_DB_BIN="/tmp/tinode-db"
TINODE_SRV_BIN="/tmp/tinode-server"
TINODE_STATIC_DIR="${TINODE_STATIC_DIR:-${ROOT_DIR}/tinode-webapp}"

kill_if_running() {
  local pid_file="$1"
  local process_pattern="${2:-}"
  if [[ -f "${pid_file}" ]]; then
    local pid
    pid="$(cat "${pid_file}" 2>/dev/null || true)"
    if [[ -n "${pid}" ]] && kill -0 "${pid}" 2>/dev/null; then
      kill "${pid}" 2>/dev/null || true
      sleep 0.5
    fi
    rm -f "${pid_file}"
  fi

  if [[ -n "${process_pattern}" ]]; then
    pkill -f "${process_pattern}" 2>/dev/null || true
    sleep 0.5
  fi
}

wait_http() {
  local url="$1"
  local name="$2"
  for _ in $(seq 1 60); do
    if curl -fsS "${url}" >/dev/null 2>&1; then
      echo "[start] ${name} ready: ${url}"
      return 0
    fi
    sleep 1
  done
  echo "[start] ERROR: ${name} not ready: ${url}" >&2
  return 1
}

echo "[start] Building PocketBase gateway..."
(
  cd "${ROOT_DIR}/pb-tinode"
  go build -o "${PB_BIN}" .
)

echo "[start] Building Tinode binaries..."
(
  cd "${ROOT_DIR}/tinode-chat/tinode-db"
  go build -tags mysql -o "${TINODE_DB_BIN}" .
)
(
  cd "${ROOT_DIR}/tinode-chat/server"
  go build -tags mysql -o "${TINODE_SRV_BIN}" .
)

echo "[start] Building Tinode webapp..."
(
  cd "${ROOT_DIR}/tinode-webapp"
  if [[ ! -d node_modules ]]; then
    npm install
  fi
  npm run build >/tmp/tinode-webapp-build.log 2>&1
)

echo "[start] Preparing MySQL users and database..."
mysql -uroot <<SQL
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

echo "[start] Initializing Tinode schema if needed..."
"${TINODE_DB_BIN}" --config="${TINODE_DB_CONF}" >/tmp/tinode-public-db-init.log 2>&1 || {
  if ! rg -q "Database exists, version is correct|Database successfully created" /tmp/tinode-public-db-init.log; then
    cat /tmp/tinode-public-db-init.log >&2
    exit 1
  fi
}

PB_REST_AUTH_URL="http://127.0.0.1:8090/_tinode/?key=${TINODE_REST_KEY}"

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

mkdir -p "${PB_DATA_DIR}"

echo "[start] Ensuring PocketBase superuser exists..."
"${PB_BIN}" --dir "${PB_DATA_DIR}" superuser upsert "${SU_EMAIL}" "${SU_PASS}" >/tmp/pb-public-superuser.log 2>&1

kill_if_running "${PB_PID_FILE}" "${PB_BIN} --dir ${PB_DATA_DIR} serve --http ${PB_HTTP_ADDR}"
kill_if_running "${TINODE_PID_FILE}" "${TINODE_SRV_BIN} --config ${TINODE_CONF} --static_data ${TINODE_STATIC_DIR}"

echo "[start] Starting PocketBase..."
(
  export TINODE_REST_KEY
  export TINODE_REST_ALLOWED_IPS
  export TINODE_ALLOWED_AUTH_COLLECTIONS
  nohup "${PB_BIN}" --dir "${PB_DATA_DIR}" serve --http "${PB_HTTP_ADDR}" >"${PB_LOG}" 2>&1 &
  echo $! > "${PB_PID_FILE}"
)

wait_http "${PB_LOCAL_URL}/api/health" "PocketBase"

echo "[start] Starting Tinode..."
(
  nohup "${TINODE_SRV_BIN}" --config "${TINODE_CONF}" --static_data "${TINODE_STATIC_DIR}" >"${TINODE_LOG}" 2>&1 &
  echo $! > "${TINODE_PID_FILE}"
)

for _ in $(seq 1 60); do
  if curl -fsS -X POST "${TINODE_LOCAL_URL}/v0/channels/lp?apikey=AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K" >/dev/null 2>&1; then
    echo "[start] Tinode ready: ${TINODE_PUBLIC_URL}"
    break
  fi
  sleep 1
done

echo "[start] Public access summary"
echo "PocketBase: ${PB_PUBLIC_URL}"
echo "Tinode:     ${TINODE_PUBLIC_URL}"
echo "PB pid:     $(cat "${PB_PID_FILE}")"
echo "Tinode pid: $(cat "${TINODE_PID_FILE}")"
echo "PB log:     ${PB_LOG}"
echo "Tinode log: ${TINODE_LOG}"
echo
echo "[start] Cloud security group / host firewall still must allow inbound TCP 8090 and 6060."
echo "[start] '_tinode/*' remains local-only because Tinode calls PocketBase via 127.0.0.1 and the gateway only allows ${TINODE_REST_ALLOWED_IPS}."
