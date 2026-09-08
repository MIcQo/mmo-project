#!/usr/bin/env bash
set -euo pipefail

# tools/backup.sh: Creates an atomic PostgreSQL dump and Redis snapshot.
# Usage: ./tools/backup.sh [output_dir]

BACKUP_DIR="${1:-./backups}"
TIMESTAMP=$(date +%Y%m%d_%H%M%S)
ARCHIVE_NAME="mmo_backup_${TIMESTAMP}.tar.gz"
WORK_DIR=$(mktemp -d)

trap 'rm -rf "${WORK_DIR}"' EXIT

mkdir -p "${BACKUP_DIR}" "${WORK_DIR}"
echo "==> Starting MMO backup at ${TIMESTAMP}..."

# 1. PostgreSQL Backup
PG_FILE="${WORK_DIR}/postgres.sql"
if docker compose ps -q postgres &>/dev/null && [ -n "$(docker compose ps -q postgres)" ]; then
    echo "--> Dumping Postgres database via Docker..."
    docker compose exec -T postgres pg_dump --clean --if-exists -U mmo -d mmo > "${PG_FILE}"
elif command -v pg_dump &>/dev/null; then
    DB_URL="${MMO_DB_URL:-postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable}"
    echo "--> Dumping Postgres database via pg_dump (${DB_URL})..."
    pg_dump --clean --if-exists "${DB_URL}" > "${PG_FILE}"
else
    echo "ERROR: Neither docker compose postgres nor pg_dump available" >&2
    exit 1
fi

if [ ! -s "${PG_FILE}" ]; then
    echo "ERROR: Postgres dump is empty" >&2
    exit 1
fi

# 2. Redis Snapshot
REDIS_FILE="${WORK_DIR}/redis.rdb"
if docker compose ps -q redis &>/dev/null && [ -n "$(docker compose ps -q redis)" ]; then
    echo "--> Triggering Redis background save..."
    docker compose exec -T redis redis-cli bgsave >/dev/null || true
    sleep 1
    # Check if dump.rdb exists in container
    docker compose exec -T redis cat /data/dump.rdb > "${REDIS_FILE}" 2>/dev/null || true
fi

# 3. Write metadata
cat << METADATA > "${WORK_DIR}/metadata.json"
{
  "timestamp": "${TIMESTAMP}",
  "date": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "pg_size": $(wc -c < "${PG_FILE}" | tr -d ' '),
  "has_redis": $([ -f "${REDIS_FILE}" ] && echo "true" || echo "false")
}
METADATA

# 4. Generate internal manifest
MANIFEST_TMP=$(mktemp)
(cd "${WORK_DIR}" && {
    FILES="postgres.sql metadata.json"
    [ -f "redis.rdb" ] && FILES="${FILES} redis.rdb"
    if command -v shasum &>/dev/null; then
        shasum -a 256 ${FILES}
    else
        sha256sum ${FILES}
    fi
} > "${MANIFEST_TMP}")
mv "${MANIFEST_TMP}" "${WORK_DIR}/manifest.sha256"

# 5. Pack archive
TARGET_ARCHIVE="${BACKUP_DIR}/${ARCHIVE_NAME}"
tar -czf "${TARGET_ARCHIVE}" -C "${WORK_DIR}" .

# 6. Generate archive checksum
(cd "${BACKUP_DIR}" && {
    if command -v shasum &>/dev/null; then
        shasum -a 256 "${ARCHIVE_NAME}"
    else
        sha256sum "${ARCHIVE_NAME}"
    fi
} > "${ARCHIVE_NAME}.sha256")

ARCHIVE_SIZE=$(du -h "${TARGET_ARCHIVE}" | cut -f1)
echo "==> Backup completed successfully!"
echo "    File: ${TARGET_ARCHIVE} (${ARCHIVE_SIZE})"
echo "    Checksum: ${TARGET_ARCHIVE}.sha256"
