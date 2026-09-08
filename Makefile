GODOT ?= $(shell command -v godot 2>/dev/null || echo /Applications/Godot.app/Contents/MacOS/Godot)
DB_URL ?= postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable
REDIS_ADDR ?= localhost:6380

.PHONY: up down reset migrate seed gen run build test e2e client client-test client2 loadtest check-assets fmt vet

up:
	docker compose up -d
	@echo "waiting for postgres..."
	@until docker compose exec -T postgres pg_isready -U mmo -d mmo >/dev/null 2>&1; do sleep 0.5; done
	@echo "postgres ready on :5433, redis on :6380"

down:
	docker compose down

reset:
	docker compose down -v
	$(MAKE) up
	$(MAKE) migrate

migrate:
	cd server && go run ./cmd/gameserver -migrate-only

seed:
	cd server && go run ./cmd/mapgen \
		-grid-dir data/maps \
		-height-dir ../client/assets/maps

gen:
	cd tools/packetgen && go run . \
		-schema ../../schema/packets.yaml \
		-go-out ../../server/internal/protocol/packets_gen.go \
		-gd-out ../../client/scripts/net/Packets.gd

build:
	cd server && go build -o ../bin/gameserver ./cmd/gameserver
	cd server && go build -o ../bin/authserver ./cmd/authserver

run: build
	GOGC=400 GOMEMLIMIT=2GiB ./bin/gameserver

# Verifies that every animation name EntityView.gd asks for exists in every
# character and mob model. A typo there fails silently at runtime.
check-assets:
	python3 tools/check_assets.py

test: check-assets
	$(MAKE) gen
	@git diff --quiet -- server/internal/protocol/packets_gen.go client/scripts/net/Packets.gd 2>/dev/null \
		|| echo "note: generated files differ from committed versions (run 'make gen' and commit)"
	cd server && go test ./internal/... ./cmd/...

e2e: build
	cd server && go test -v -count=1 -timeout 600s ./test/...

loadtest: build
	cd server && go run ./cmd/loadtest -clients 150 -duration 5m

client:
	$(GODOT) --path client

client-test: build
	GODOT="$(GODOT)" tools/client_test.sh

client2:
	$(GODOT) --path client & sleep 2 && $(GODOT) --path client

fmt:
	cd server && go fmt ./...
	cd tools/packetgen && go fmt ./...

vet:
	cd server && go vet ./...
