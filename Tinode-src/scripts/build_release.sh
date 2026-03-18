#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${1:-${VERSION:-v1.0.0}}"
GOOS="${GOOS:-linux}"
GOARCH="${GOARCH:-amd64}"
BUILDSTAMP="$(date -u '+%Y%m%dT%H:%M:%SZ')"
BUNDLE_NAME="tinode-box-${GOOS}-${GOARCH}-${VERSION}"
DIST_ROOT="${ROOT_DIR}/dist"
DIST_DIR="${DIST_ROOT}/${BUNDLE_NAME}"
ARCHIVE_PATH="${DIST_ROOT}/${BUNDLE_NAME}.tar.gz"

rm -rf "${DIST_DIR}" "${ARCHIVE_PATH}"
mkdir -p "${DIST_DIR}/bin" "${DIST_ROOT}"

rsync -a --delete "${ROOT_DIR}/packaging/release-template/" "${DIST_DIR}/"

(
  cd "${ROOT_DIR}/src/tinode-chat"
  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath \
    -ldflags "-s -w -X main.buildstamp=${BUILDSTAMP}" \
    -tags "mysql nopush" \
    -o "${DIST_DIR}/bin/tinode" ./server

  CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" \
    go build -trimpath \
    -ldflags "-s -w" \
    -tags "mysql" \
    -o "${DIST_DIR}/bin/init-db" ./tinode-db
)

printf '%s\n' "${VERSION}" > "${DIST_DIR}/VERSION"

if git -C "${ROOT_DIR}" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git -C "${ROOT_DIR}" rev-parse HEAD > "${DIST_DIR}/COMMIT"
fi

tar czf "${ARCHIVE_PATH}" -C "${DIST_ROOT}" "${BUNDLE_NAME}"

printf 'built: %s\n' "${DIST_DIR}"
printf 'archive: %s\n' "${ARCHIVE_PATH}"
