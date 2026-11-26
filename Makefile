.PHONY: build build-agent build-web run dry-run dev test vet check

build-web:
	cd web && npm ci && npm run build

build-agent:
	docker build -f Dockerfile.agent -t kk-factory-agent:latest .

build: build-web
	go build -o factory ./cmd/factory

run: build
	./factory

dry-run: build
	./factory --dry-run --once

dev: build-web
	air

test:
	go test -race ./...

vet:
	go vet ./...
	test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)

# Everything CI runs.
check: vet test build-web
