#!/usr/bin/env bash
set -euo pipefail

# tools/restore.sh: Restores PostgreSQL dump and Redis snapshot from backup archive.
# Usage: ./tools/restore.sh [--yes] <backup_archive.tar.gz>

AUTO_CONFIRM=0
ARCHIVE=""

for arg in "$@"; do
    case "$arg" in
        --yes|-y)
            AUTO_CONFIRM=1
            ;;
        *)
            if [ -z "${ARCHIVE}" ]; then
                ARCHIVE="$arg"
            fi
            ;;
    esac
done

if [ -z "${ARCHIVE}" ]; then
    echo "Usage: $0 [--yes] <backup_archive.tar.gz>" >&2
    exit 1
fi

if [ ! -f "${ARCHIVE}" ]; then
    echo "ERROR: Backup archive not found: ${ARCHIVE}" >&2
    exit 1
fi

if [ "${AUTO_CONFIRM}" -ne 1 ]; then
    read -p "WARNING: This will overwrite current database state! Proceed? [y/N] " -n 1 -r
    echo
    if [[ ! $REPLY =~ ^[Yy]$ ]]; then
        echo "Aborted."
        exit 0
    fi
fi

if [ -f "${ARCHIVE}.sha256" ]; then
    echo "==> Verifying archive SHA256 checksum..."
    (cd "$(dirname "${ARCHIVE}")" && {
        if command -v shasum &>/dev/null; then
            shasum -a 256 -c "$(basename "${ARCHIVE}").sha256"
        else
            sha256sum -c "$(basename "${ARCHIVE}").sha256"
        fi
    })
fi

WORK_DIR=$(mktemp -d)
trap 'rm -rf "${WORK_DIR}"' EXIT

echo "==> Extracting backup archive..."
tar -xzf "${ARCHIVE}" -C "${WORK_DIR}"

if [ -f "${WORK_DIR}/manifest.sha256" ]; then
    echo "==> Verifying internal manifest checksums..."
    (cd "${WORK_DIR}" && {
        if command -v shasum &>/dev/null; then
            shasum -a 256 -c manifest.sha256
        else
            sha256sum -c manifest.sha256
        fi
    })
fi

if [ ! -f "${WORK_DIR}/postgres.sql" ]; then
    echo "ERROR: Invalid backup archive: missing postgres.sql" >&2
    exit 1
fi

echo "==> Restoring Postgres database..."
if docker compose ps -q postgres &>/dev/null && [ -n "$(docker compose ps -q postgres)" ]; then
    docker compose exec -T postgres psql -U mmo -d mmo < "${WORK_DIR}/postgres.sql" >/dev/null
elif command -v psql &>/dev/null; then
    DB_URL="${MMO_DB_URL:-postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable}"
    psql "${DB_URL}" < "${WORK_DIR}/postgres.sql" >/dev/null
else
    echo "ERROR: Neither docker compose postgres nor psql available" >&2
    exit 1
fi

echo "==> Applying database migrations..."
if [ -f "./bin/gameserver" ]; then
    ./bin/gameserver -migrate-only
elif [ -f "./server/bin/gameserver" ]; then
    ./server/bin/gameserver -migrate-only
else
    (cd server && go run ./cmd/gameserver -migrate-only)
fi

echo "==> Restore completed successfully from ${ARCHIVE}!"
