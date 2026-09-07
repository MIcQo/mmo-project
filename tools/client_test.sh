#!/usr/bin/env bash
# Boot a server on an ephemeral port and run the client's headless smoke test
# against it. Invoked by `make client-test`.
#
# The launch shape is copied from server/test/harness.go: -ready-file plus
# MMO_LISTEN_ADDR=127.0.0.1:0, so this can run beside a development server
# without fighting it for a port. Preconditions are the same as `make e2e` --
# `make up && make migrate && make seed`.
set -euo pipefail

GODOT="${GODOT:?GODOT must be set}"
BIN="${BIN:-bin/gameserver}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if [ ! -f client/assets/maps/map01.height ]; then
	echo "client-test: client/assets/maps/map01.height is missing -- run \`make seed\` first" >&2
	exit 1
fi

READY="$(mktemp -t mmo-client-test)"
rm -f "$READY"

cleanup() {
	if [ -n "${SERVER_PID:-}" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
		kill "$SERVER_PID" 2>/dev/null || true
		wait "$SERVER_PID" 2>/dev/null || true
	fi
	rm -f "$READY"
	# Every run registers a fresh account, so without this the dev database
	# accumulates one per invocation forever. Best-effort: the e2e suite does
	# the same DELETE from Go, and a missing docker is not a test failure.
	docker compose exec -T postgres psql -U mmo -d mmo \
		-c "DELETE FROM accounts WHERE username LIKE 'smoke%'" >/dev/null 2>&1 || true
	rm -f /tmp/mmo-client-test-*.log 2>/dev/null || true
}
trap cleanup EXIT

MMO_LISTEN_ADDR=127.0.0.1:0 \
MMO_DB_URL="${MMO_DB_URL:-postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable}" \
MMO_REDIS_ADDR="${MMO_REDIS_ADDR:-localhost:6380}" \
MMO_LOG_LEVEL=warn \
MMO_METRICS_ADDR= \
	"$BIN" -ready-file "$READY" &
SERVER_PID=$!

for _ in $(seq 1 400); do
	[ -s "$READY" ] && break
	kill -0 "$SERVER_PID" 2>/dev/null || { echo "client-test: the server exited during boot" >&2; exit 1; }
	sleep 0.05
done
if [ ! -s "$READY" ]; then
	echo "client-test: the server never became ready" >&2
	exit 1
fi

ADDR="$(cat "$READY")"
echo "client-test: server on $ADDR"

# A fresh account per run: the smoke test must not depend on state a previous
# run left behind, and it must not be the thing that leaves state behind either.
#
# Kept short on purpose. auth.ValidateCharacterName allows 2-16 characters, so a
# full epoch plus a pid overflows it and the run dies as an unexplained timeout
# at character select.
SUFFIX="$(date +%s | tail -c 7)$((RANDOM % 100))"
USERNAME="smoke$SUFFIX"
CHARNAME="Smoke$SUFFIX"

run_client() {
	MMO_SMOKE_TEST=1 \
	MMO_AUTOLOGIN_HOST="$ADDR" \
	MMO_AUTOLOGIN_USER="$USERNAME" \
	MMO_AUTOLOGIN_PASS="smoketest1" \
	MMO_AUTOLOGIN_CHAR="$CHARNAME" \
	MMO_AUTOLOGIN_REGISTER="$1" \
	MMO_SMOKE_EXPECT_ARMED="${2:-0}" \
		"$GODOT" --headless --path client
}

psql_do() {
	docker compose exec -T postgres psql -U mmo -d mmo "$@"
}

# Pass 1 registers the account and creates the character. It asserts everything
# it can about an unarmed character and quits.
echo "client-test: pass 1, unarmed"
run_client 1

# Then give that character a weapon and do it again. The animation table is
# per-weapon -- an unarmed character plays Unarmed_Idle and exercises none of
# the weapon clips -- so a pass that only ever ran unarmed would not notice a
# whole column of the table going missing. This is the gap that let a weapon-clip
# regression through once.
WEAPON_VNUM="${WEAPON_VNUM:-105}"   # Battle Axe: 2H_Melee_*, the longest clips
CHAR_ID="$(psql_do -tAc "SELECT id FROM characters WHERE name='$CHARNAME'" | tr -d '[:space:]')"
if [ -z "$CHAR_ID" ]; then
	echo "client-test: character $CHARNAME was never created -- pass 1 did not reach the world" >&2
	exit 1
fi
psql_do -c "INSERT INTO item_instances (vnum, count, owner_char_id, \"window\", slot) VALUES ($WEAPON_VNUM, 1, $CHAR_ID, 1, 0)" >/dev/null

# And move the character well away from the spawn safezone before pass 2. The
# town is map content and must be built in the same place for everybody; it was
# anchored on the player's own entry position once, which put a different
# village on every client's screen. That bug is invisible from a character that
# enters standing on the safezone, because the two coincide there.
#
# (170, 160) is open ground: clear of the safezone at (128,128) r=8, clear of
# the rock cluster at (150,128) r=8, and west of the river at x=200.
psql_do -c "UPDATE characters SET x = 170, y = 160 WHERE id = $CHAR_ID" >/dev/null

echo "client-test: pass 2, armed (vnum $WEAPON_VNUM), entering away from the safezone"
run_client 0 1

# Pass 3 crosses a warp. The client rebuilds its whole world on arrival -- a new
# collision grid, a new heightmap, a new navigation graph, every entity from the
# old map dropped -- and none of that is exercised by a session that stays on
# one map. EnterWorld arriving a second time used to fire into a freed node.
#
# The character is put on the pad and levelled past the gate; walking there
# would work too and would take a minute of wall clock for nothing extra.
WARP_MAP="${WARP_MAP:-1}"
WARP_X="${WARP_X:-176}"
WARP_Y="${WARP_Y:-176}"
WARP_TARGET_MAP="${WARP_TARGET_MAP:-2}"
psql_do -c "UPDATE characters SET map_id = $WARP_MAP, x = $WARP_X, y = $WARP_Y, level = 10, \
	progress_version = progress_version + 100 WHERE id = $CHAR_ID" >/dev/null

echo "client-test: pass 3, arriving on map $WARP_TARGET_MAP through a warp"
MMO_SMOKE_EXPECT_MAP="$WARP_TARGET_MAP" run_client 0 1
