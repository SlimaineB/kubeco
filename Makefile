BINARY  := kubeco
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/slim/kubeco/internal/version.Version=$(VERSION) \
	-X github.com/slim/kubeco/internal/version.Commit=$(COMMIT) \
	-X github.com/slim/kubeco/internal/version.Date=$(DATE)

.PHONY: all build test vet fmt tidy run server collector mock docker up down logs clean

all: build

build:
	@mkdir -p bin
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/kubeco
	go build -trimpath -o bin/mock-opencost ./cmd/mock-opencost

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

tidy:
	go mod tidy

run: build
	./bin/$(BINARY) all -config config.yaml

server: build
	./bin/$(BINARY) server -config config.yaml

collector: build
	./bin/$(BINARY) collector -config config.yaml

mock: build
	./bin/mock-opencost -addr :9003 -pods 2000 -namespaces 40

docker:
	docker build --target kubeco -t kubeco:$(VERSION) .

up:
	docker compose up --build

down:
	docker compose down -v

logs:
	docker compose logs -f kubeco

clean:
	rm -rf bin
