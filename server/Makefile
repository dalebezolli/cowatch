ADDR ?= 127.0.0.1:9090

.PHONY: build run vet fmt
build: vet
	go build -o bin/server ./cmd/server

run:
	go run ./cmd/server -addr "$(ADDR)"

vet:
	go vet ./...

fmt:
	go fmt ./...
