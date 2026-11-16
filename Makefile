SHELL := /bin/sh
BIN := bin/pika
GO ?= go
CGO_ENABLED ?= 0
export CGO_ENABLED

.PHONY: all build fmt test vet integration rootless-integration check clean

all: check

build:
	$(GO) build -trimpath -o $(BIN) ./cmd/pika

fmt:
	$(GO) fmt ./...

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

integration: build
	python3 ./test/integration/run.py

rootless-integration: build
	python3 ./test/integration/rootless.py

check: vet test build

clean:
	rm -rf bin
