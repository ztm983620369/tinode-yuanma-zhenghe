#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONFIG_DIR="${ROOT_DIR}/config"
LOG_DIR="${ROOT_DIR}/log"
RUN_DIR="${ROOT_DIR}/run"
UPLOAD_DIR="${ROOT_DIR}/uploads"

MYSQL_DSN="${TINODE_MYSQL_DSN:-}"
PUBLIC_URL="${TINODE_PUBLIC_URL:-}"
LISTEN="${TINODE_LISTEN:-:6060}"
GRPC_LISTEN="${TINODE_GRPC_LISTEN:-:16060}"
FORCE=0
NO_START=0

usage() {
  cat <<'EOF'
Usage:
  bash install.sh [options]

Options:
  --mysql-dsn <dsn>        MySQL DSN, e.g. root:pass@tcp(127.0.0.1:3306)/tinode?parseTime=true&collation=utf8mb4_0900_ai_ci
  --public-url <url>       Public URL, default auto-detected from local IP and listen port
  --listen <:port>         HTTP listen address, default :6060
  --grpc-listen <:port>    gRPC listen address, default :16060
  --force                  Overwrite existing generated config
  --no-start               Only generate config and initialize DB, do not start service
EOF
}

random_b64() {
  local bytes="${1:-32}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 "${bytes}" | tr -d '\n'
  else
    head -c "${bytes}" /dev/urandom | base64 | tr -d '\n'
  fi
}

listen_port() {
  printf '%s' "$1" | awk -F: '{print $NF}'
}

detect_public_url() {
  local ip
  ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
  if [ -z "${ip}" ]; then
    ip="127.0.0.1"
  fi
  printf 'http://%s:%s\n' "${ip}" "$(listen_port "${LISTEN}")"
}

detect_default_dsn() {
  local socket
  for socket in /var/run/mysqld/mysqld.sock /tmp/mysql.sock /run/mysqld/mysqld.sock; do
    if [ -S "${socket}" ]; then
      printf 'root@unix(%s)/tinode?parseTime=true&collation=utf8mb4_0900_ai_ci\n' "${socket}"
      return 0
    fi
  done
  return 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --mysql-dsn)
      MYSQL_DSN="$2"
      shift 2
      ;;
    --public-url)
      PUBLIC_URL="$2"
      shift 2
      ;;
    --listen)
      LISTEN="$2"
      shift 2
      ;;
    --grpc-listen)
      GRPC_LISTEN="$2"
      shift 2
      ;;
    --force)
      FORCE=1
      shift
      ;;
    --no-start)
      NO_START=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

mkdir -p "${CONFIG_DIR}" "${LOG_DIR}" "${RUN_DIR}" "${UPLOAD_DIR}"

if [ -z "${MYSQL_DSN}" ]; then
  MYSQL_DSN="$(detect_default_dsn || true)"
fi
if [ -z "${MYSQL_DSN}" ]; then
  echo "missing MySQL DSN, use --mysql-dsn" >&2
  exit 1
fi

if [ -z "${PUBLIC_URL}" ]; then
  PUBLIC_URL="$(detect_public_url)"
fi

if [ "${FORCE}" != "1" ] && [ -f "${ROOT_DIR}/env.sh" ]; then
  echo "existing installation detected, use --force to overwrite generated config" >&2
  exit 1
fi

UID_KEY="$(random_b64 16)"
API_KEY_SALT="$(random_b64 32)"
TOKEN_KEY="$(random_b64 32)"

cat > "${ROOT_DIR}/env.sh" <<EOF
#!/usr/bin/env bash
export TINODE_ROOT_DIR="${ROOT_DIR}"
export TINODE_PUBLIC_URL="${PUBLIC_URL}"
export TINODE_LISTEN="${LISTEN}"
export TINODE_GRPC_LISTEN="${GRPC_LISTEN}"
export TINODE_MYSQL_DSN="${MYSQL_DSN}"
EOF

cat > "${CONFIG_DIR}/tinode-db.conf" <<EOF
{
  "p2p_delete_enabled": true,
  "store_config": {
    "uid_key": "${UID_KEY}",
    "use_adapter": "mysql",
    "adapters": {
      "mysql": {
        "database": "tinode",
        "dsn": "${MYSQL_DSN}"
      }
    }
  }
}
EOF

cat > "${CONFIG_DIR}/tinode.conf" <<EOF
{
  "listen": "${LISTEN}",
  "api_path": "/",
  "cache_control": 39600,
  "static_mount": "/",
  "grpc_listen": "${GRPC_LISTEN}",
  "grpc_keepalive_enabled": true,
  "api_key_salt": "${API_KEY_SALT}",
  "expvar": "/debug/vars",
  "server_status": "/debug/status",
  "use_x_forwarded_for": true,
  "default_country_code": "US",
  "p2p_delete_enabled": true,
  "msg_delete_age": 600,
  "media": {
    "use_handler": "fs",
    "max_size": 33554432,
    "gc_period": 60,
    "gc_block_size": 100,
    "handlers": {
      "fs": {
        "upload_dir": "${UPLOAD_DIR}",
        "cache_control": "max-age=86400",
        "cors_origins": ["*"]
      }
    }
  },
  "tls": {
    "enabled": false
  },
  "auth_config": {
    "logical_names": [],
    "basic": {
      "add_to_tags": true,
      "min_login_length": 2,
      "min_password_length": 6
    },
    "token": {
      "expire_in": 1209600,
      "serial_num": 1,
      "key": "${TOKEN_KEY}"
    },
    "code": {
      "expire_in": 900,
      "max_retries": 3,
      "code_length": 6
    }
  },
  "store_config": {
    "uid_key": "${UID_KEY}",
    "max_results": 1024,
    "use_adapter": "mysql",
    "adapters": {
      "mysql": {
        "database": "tinode",
        "dsn": "${MYSQL_DSN}"
      }
    }
  },
  "push": []
}
EOF

chmod +x "${ROOT_DIR}/env.sh"

"${ROOT_DIR}/bin/init-db" --config="${CONFIG_DIR}/tinode-db.conf"

if [ "${NO_START}" = "0" ]; then
  bash "${ROOT_DIR}/start.sh"
fi

printf 'installed at: %s\n' "${ROOT_DIR}"
printf 'public url: %s\n' "${PUBLIC_URL}"
