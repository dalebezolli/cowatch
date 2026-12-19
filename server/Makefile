ADDR ?= 127.0.0.1:9090
DEBUGGER := "$$(go env GOBIN)/dlv"

.PHONY: build run vet fmt
build: vet
	go build -o bin/server ./cmd/server

debug:
	${DEBUGGER} debug ./cmd/server -- -addr "${ADDR}"

run:
	go run ./cmd/server -addr "$(ADDR)"

vet:
	go vet ./...

fmt:
	go fmt ./...
