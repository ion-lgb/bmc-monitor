.PHONY: test build web-build infra-up infra-down dev-allinone

test:
	go test -v -race ./...

web-build:
	cd web && npm run build
	rm -rf internal/webui/dist/*
	cp -r web/dist/* internal/webui/dist/

build: web-build
	mkdir -p bin
	go build -o bin/bmc-api ./cmd/bmc-api
	go build -o bin/bmc-collector ./cmd/bmc-collector
	go build -o bin/bmc-ingester ./cmd/bmc-ingester
	go build -o bin/bmc-alerter ./cmd/bmc-alerter
	go build -o bin/bmc-allinone ./cmd/bmc-allinone
	go build -o bin/bmc-migrate ./cmd/bmc-migrate
	go build -o bin/bmc-bench ./cmd/bmc-bench

infra-up:
	docker compose -f deploy/docker-compose.yml up -d timescaledb nats

infra-down:
	docker compose -f deploy/docker-compose.yml down

dev-allinone: infra-up
	SEED_MOCK_SERVERS=6 STATIC_DIR=web/dist go run ./cmd/bmc-allinone
